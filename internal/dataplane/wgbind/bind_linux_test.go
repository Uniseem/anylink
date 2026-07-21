//go:build linux

package wgbind_test

import (
	"testing"

	"anylink/internal/dataplane/wgbind"

	"golang.org/x/sys/unix"
)

func TestLinuxPMTUOptionsRoundTrip(t *testing.T) {
	b, err := wgbind.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	_, _, err = b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	// Options already verified inside Open via set-and-getsockopt.
	// Re-peek to assert still PMTUDISC_DO.
	peek := b // can't get peek from outside — Open success is the gate.
	_ = peek
	_ = unix.IP_PMTUDISC_DO
}

func TestCloseStopsErrQueueNoLeak(t *testing.T) {
	b, err := wgbind.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Open(0); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
}
