//go:build linux

package wgbind

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"

	"golang.zx2c4.com/wireguard/conn"
)

// peekableUDPBind is a minimal Linux Bind with PeekLookAtSocketFd.
// Required because pinned wireguard-go only builds PeekLookAtSocketFd for android.
type peekableUDPBind struct {
	mu     sync.Mutex
	ipv4   *net.UDPConn
	ipv6   *net.UDPConn
	closed bool
}

func newPeekableUDPBind() *peekableUDPBind {
	return &peekableUDPBind{}
}

var (
	_ conn.Bind               = (*peekableUDPBind)(nil)
	_ conn.PeekLookAtSocketFd = (*peekableUDPBind)(nil)
)

func (b *peekableUDPBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ipv4 != nil || b.ipv6 != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}

	var fns []conn.ReceiveFunc
	var v4port, v6port uint16

	c4, p4, err4 := listenUDP("udp4", port)
	if err4 == nil {
		b.ipv4 = c4
		v4port = uint16(p4)
		fns = append(fns, makeRecv(c4))
	}
	c6, p6, err6 := listenUDP("udp6", port)
	if err6 == nil {
		b.ipv6 = c6
		v6port = uint16(p6)
		fns = append(fns, makeRecv(c6))
	}
	if len(fns) == 0 {
		return nil, 0, errorsJoin(err4, err6)
	}
	actual := v4port
	if actual == 0 {
		actual = v6port
	}
	return fns, actual, nil
}

func listenUDP(network string, port uint16) (*net.UDPConn, int, error) {
	lc := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			return c.Control(func(fd uintptr) {
				_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
			})
		},
	}
	pc, err := lc.ListenPacket(context.Background(), network, ":"+strconv.Itoa(int(port)))
	if err != nil {
		return nil, 0, err
	}
	uc := pc.(*net.UDPConn)
	addr := uc.LocalAddr().(*net.UDPAddr)
	return uc, addr.Port, nil
}

func makeRecv(uc *net.UDPConn) conn.ReceiveFunc {
	return func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		if len(packets) == 0 {
			return 0, nil
		}
		n, addr, err := uc.ReadFromUDPAddrPort(packets[0])
		if err != nil {
			return 0, err
		}
		sizes[0] = n
		eps[0] = &stdEndpoint{addr: addr}
		return 1, nil
	}
}

func (b *peekableUDPBind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	var err error
	if b.ipv4 != nil {
		err = b.ipv4.Close()
		b.ipv4 = nil
	}
	if b.ipv6 != nil {
		if e := b.ipv6.Close(); e != nil && err == nil {
			err = e
		}
		b.ipv6 = nil
	}
	return err
}

func (b *peekableUDPBind) SetMark(uint32) error { return nil }

func (b *peekableUDPBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	se, ok := ep.(*stdEndpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	var uc *net.UDPConn
	if se.addr.Addr().Is4() {
		uc = b.ipv4
	} else {
		uc = b.ipv6
	}
	if uc == nil {
		return net.ErrClosed
	}
	for _, buf := range bufs {
		if _, err := uc.WriteToUDPAddrPort(buf, se.addr); err != nil {
			return err
		}
	}
	return nil
}

func (b *peekableUDPBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	return &stdEndpoint{addr: ap}, nil
}

func (b *peekableUDPBind) BatchSize() int { return 1 }

func (b *peekableUDPBind) PeekLookAtSocketFd4() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ipv4 == nil {
		return -1, net.ErrClosed
	}
	return fdOf(b.ipv4)
}

func (b *peekableUDPBind) PeekLookAtSocketFd6() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ipv6 == nil {
		return -1, net.ErrClosed
	}
	return fdOf(b.ipv6)
}

func fdOf(uc *net.UDPConn) (int, error) {
	sc, err := uc.SyscallConn()
	if err != nil {
		return -1, err
	}
	var fd int
	var ctrlErr error
	err = sc.Control(func(f uintptr) {
		fd = int(f)
	})
	if err != nil {
		return -1, err
	}
	return fd, ctrlErr
}

type stdEndpoint struct {
	addr netip.AddrPort
	src  netip.Addr
}

func (e *stdEndpoint) ClearSrc()             { e.src = netip.Addr{} }
func (e *stdEndpoint) SrcToString() string   { return e.src.String() }
func (e *stdEndpoint) DstToString() string   { return e.addr.String() }
func (e *stdEndpoint) DstToBytes() []byte    { b, _ := e.addr.MarshalBinary(); return b }
func (e *stdEndpoint) DstIP() netip.Addr     { return e.addr.Addr() }
func (e *stdEndpoint) SrcIP() netip.Addr     { return e.src }

func errorsJoin(a, b error) error {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return net.OpError{Op: "listen", Err: a}
}
