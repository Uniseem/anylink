//go:build linux

package wgbind

import (
	"errors"
	"net"
	"os"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/conn"
)

type bindPlatform struct {
	stopErrQ chan struct{}
	errOnce  sync.Once
	dup4     int
	dup6     int
}

func (b *AnylinkBind) emitUnderlay(e UnderlayError) {
	select {
	case b.underlay <- e:
	default:
		b.mu.Lock()
		b.drops++
		b.mu.Unlock()
	}
}

// NewDefault builds AnylinkBind around a Linux Bind that implements PeekLookAtSocketFd.
//
// Pinned golang.zx2c4.com/wireguard only ships PeekLookAtSocketFd under the android
// build tag; §31.4 forbids silent fallback when Peek is missing. Therefore Linux
// uses peekableUDPBind (same listen semantics as StdNetBind, BatchSize=IdealBatchSize
// is not required for T03) which implements PeekLookAtSocketFd explicitly.
func NewDefault() (*AnylinkBind, error) {
	inner := newPeekableUDPBind()
	return New(inner)
}

func (b *AnylinkBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.opened {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	// WireGuard BindUpdate does Close then Open; allow reopen after Close.
	b.closed = false

	fns, actual, err := b.inner.Open(port)
	if err != nil {
		return nil, 0, err
	}

	if err := b.applyAndVerifyPMTU(); err != nil {
		_ = b.inner.Close()
		return nil, 0, err
	}

	b.plat = bindPlatform{stopErrQ: make(chan struct{})}
	if err := b.startErrorQueueReaders(); err != nil {
		close(b.plat.stopErrQ)
		b.plat = bindPlatform{}
		_ = b.inner.Close()
		return nil, 0, err
	}

	b.opened = true
	return fns, actual, nil
}

func (b *AnylinkBind) applyAndVerifyPMTU() error {
	fd4, err4 := b.peek.PeekLookAtSocketFd4()
	fd6, err6 := b.peek.PeekLookAtSocketFd6()
	if err4 != nil && err6 != nil {
		return errors.Join(ErrOptionFailed, err4, err6)
	}
	if err4 == nil {
		if err := setAndVerifyIPv4PMTU(fd4); err != nil {
			return err
		}
	}
	if err6 == nil {
		if err := setAndVerifyIPv6PMTU(fd6); err != nil {
			return err
		}
	}
	return nil
}

func setAndVerifyIPv4PMTU(fd int) error {
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_MTU_DISCOVER, unix.IP_PMTUDISC_DO); err != nil {
		return errors.Join(ErrOptionFailed, err)
	}
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_RECVERR, 1); err != nil {
		return errors.Join(ErrOptionFailed, err)
	}
	v, err := unix.GetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_MTU_DISCOVER)
	if err != nil || v != unix.IP_PMTUDISC_DO {
		return errors.Join(ErrOptionFailed, err)
	}
	v, err = unix.GetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_RECVERR)
	if err != nil || v != 1 {
		return errors.Join(ErrOptionFailed, err)
	}
	return nil
}

func setAndVerifyIPv6PMTU(fd int) error {
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER, unix.IPV6_PMTUDISC_DO); err != nil {
		return errors.Join(ErrOptionFailed, err)
	}
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, 1); err != nil {
		return errors.Join(ErrOptionFailed, err)
	}
	v, err := unix.GetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER)
	if err != nil || v != unix.IPV6_PMTUDISC_DO {
		return errors.Join(ErrOptionFailed, err)
	}
	v, err = unix.GetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_RECVERR)
	if err != nil || v != 1 {
		return errors.Join(ErrOptionFailed, err)
	}
	return nil
}

func (b *AnylinkBind) startErrorQueueReaders() error {
	stop := b.plat.stopErrQ
	if fd, err := b.peek.PeekLookAtSocketFd4(); err == nil {
		dup, err := unix.Dup(fd)
		if err != nil {
			return errors.Join(ErrOptionFailed, err)
		}
		b.plat.dup4 = dup
		go b.readErrQueue(dup, 4, stop)
	}
	if fd, err := b.peek.PeekLookAtSocketFd6(); err == nil {
		dup, err := unix.Dup(fd)
		if err != nil {
			return errors.Join(ErrOptionFailed, err)
		}
		b.plat.dup6 = dup
		go b.readErrQueue(dup, 6, stop)
	}
	return nil
}

func (b *AnylinkBind) readErrQueue(fd int, family int, stop <-chan struct{}) {
	buf := make([]byte, 2048)
	oob := make([]byte, 2048)
	for {
		select {
		case <-stop:
			return
		default:
		}
		_, _, _, _, err := unix.Recvmsg(fd, buf, oob, unix.MSG_ERRQUEUE)
		if err != nil {
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
				// brief wait via blocking recv — use poll
				pfd := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLERR}}
				_, _ = unix.Poll(pfd, 500)
				select {
				case <-stop:
					return
				default:
					continue
				}
			}
			select {
			case <-stop:
				return
			default:
				continue
			}
		}
		b.emitUnderlay(UnderlayError{
			AddressFamily: family,
			KnownPMTU:     0,
			Err:           errors.New("packet_too_big"),
		})
	}
}

func (b *AnylinkBind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened && b.plat.stopErrQ == nil {
		return b.inner.Close()
	}
	b.opened = false
	b.closed = true
	b.plat.errOnce.Do(func() {
		if b.plat.stopErrQ != nil {
			close(b.plat.stopErrQ)
		}
	})
	if b.plat.dup4 > 0 {
		_ = unix.Close(b.plat.dup4)
		b.plat.dup4 = 0
	}
	if b.plat.dup6 > 0 {
		_ = unix.Close(b.plat.dup6)
		b.plat.dup6 = 0
	}
	err := b.inner.Close()
	// Reset so a subsequent Open (BindUpdate) can start fresh readers.
	b.plat = bindPlatform{}
	return err
}

func (b *AnylinkBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	err := b.inner.Send(bufs, ep)
	if err == nil {
		return nil
	}
	if isEMSGSIZE(err) {
		size := 0
		for _, p := range bufs {
			size += len(p)
		}
		b.emitUnderlay(UnderlayError{
			Endpoint:      ep.DstToString(),
			AddressFamily: addrFamily(ep),
			AttemptedSize: size,
			KnownPMTU:     0,
			Err:           err,
		})
		return err
	}
	return err
}

func isEMSGSIZE(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) && errno == unix.EMSGSIZE {
		return true
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return isEMSGSIZE(op.Err)
	}
	var se *os.SyscallError
	if errors.As(err, &se) {
		return isEMSGSIZE(se.Err)
	}
	return false
}

func addrFamily(ep conn.Endpoint) int {
	if ep == nil {
		return 0
	}
	ip := ep.DstIP()
	if ip.Is4() {
		return 4
	}
	if ip.Is6() {
		return 6
	}
	return 0
}
