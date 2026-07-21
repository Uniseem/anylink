package wgbind_test

import (
	"errors"
	"runtime"
	"testing"

	"anylink/internal/dataplane/wgbind"

	"golang.zx2c4.com/wireguard/conn"
)

type nopBind struct{}

func (nopBind) Open(uint16) ([]conn.ReceiveFunc, uint16, error) { return nil, 0, nil }
func (nopBind) Close() error                                    { return nil }
func (nopBind) SetMark(uint32) error                            { return nil }
func (nopBind) Send([][]byte, conn.Endpoint) error              { return nil }
func (nopBind) ParseEndpoint(string) (conn.Endpoint, error)     { return nil, errors.New("x") }
func (nopBind) BatchSize() int                                  { return 1 }

func TestRejectInnerWithoutPeek(t *testing.T) {
	_, err := wgbind.New(nopBind{})
	if !errors.Is(err, wgbind.ErrPeekUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestNewDefaultPlatform(t *testing.T) {
	b, err := wgbind.NewDefault()
	if runtime.GOOS != "linux" {
		if !errors.Is(err, wgbind.ErrUnsupportedPlatform) {
			t.Fatalf("got %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	fns, port, err := b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(fns) == 0 || port == 0 {
		t.Fatalf("fns=%d port=%d", len(fns), port)
	}
	if b.BatchSize() != 1 {
		t.Fatalf("batch %d", b.BatchSize())
	}
	_ = b.UnderlayErrors()
}
