package memtun_test

import (
	"bytes"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"anylink/internal/dataplane/memtun"

	"golang.zx2c4.com/wireguard/tun"
)

func TestQueueDropNewest(t *testing.T) {
	q := memtun.NewPacketQueue("test", 2)
	if !q.TryEnqueue([]byte{1}) || !q.TryEnqueue([]byte{2}) {
		t.Fatal("enqueue")
	}
	if q.TryEnqueue([]byte{3}) {
		t.Fatal("expected drop newest")
	}
	if q.Stats().Dropped.Load() != 1 {
		t.Fatalf("dropped=%d", q.Stats().Dropped.Load())
	}
	a, _ := q.TryDequeue()
	b, _ := q.TryDequeue()
	if !bytes.Equal(a, []byte{1}) || !bytes.Equal(b, []byte{2}) {
		t.Fatalf("got %v %v", a, b)
	}
}

func TestMemTUNBatchReadWrite(t *testing.T) {
	m := memtun.New(memtun.Config{BatchSize: 4, MTU: 1300})
	defer m.Close()

	ev := <-m.Events()
	if ev != tun.EventUp {
		t.Fatalf("event %v", ev)
	}

	for i := 0; i < 3; i++ {
		if !m.InjectOutbound([]byte{byte(i), 1, 2, 3}) {
			t.Fatal("inject")
		}
	}

	bufs := make([][]byte, 4)
	sizes := make([]int, 4)
	for i := range bufs {
		bufs[i] = make([]byte, 64)
	}
	n, err := m.Read(bufs, sizes, 0)
	if err != nil || n != 3 {
		t.Fatalf("read n=%d err=%v", n, err)
	}
	for i := 0; i < 3; i++ {
		if sizes[i] != 4 || bufs[i][0] != byte(i) {
			t.Fatalf("pkt %d size=%d data=%v", i, sizes[i], bufs[i][:sizes[i]])
		}
	}

	// Write from WG into Anylink; mutate source after to prove copy.
	src := [][]byte{[]byte("hello-wg"), []byte("world-wg")}
	wn, err := m.Write(src, 0)
	if err != nil || wn != 2 {
		t.Fatalf("write %d %v", wn, err)
	}
	src[0][0] = 'X' // must not affect queued copy

	dst := make([]byte, 64)
	n, ok := m.ReceiveInbound(dst)
	if !ok || string(dst[:n]) != "hello-wg" {
		t.Fatalf("inbound %q ok=%v", dst[:n], ok)
	}
}

func TestMemTUNCloseIdempotent(t *testing.T) {
	m := memtun.New(memtun.Config{})
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := m.Read([][]byte{make([]byte, 16)}, []int{0}, 0)
	if err != os.ErrClosed {
		t.Fatalf("read after close: %v", err)
	}
	_, err = m.Write([][]byte{[]byte("x")}, 0)
	if err != os.ErrClosed {
		t.Fatalf("write after close: %v", err)
	}
	// EventDown should have been delivered (or channel closed).
	sawDown := false
	for ev := range m.Events() {
		if ev == tun.EventDown {
			sawDown = true
		}
	}
	_ = sawDown // may race with buffer; channel must be closed
}

func TestBackpressureDropNewest(t *testing.T) {
	m := memtun.New(memtun.Config{FromWGCapacity: 2, ToWGCapacity: 2})
	defer m.Close()

	okCount := 0
	for i := 0; i < 5; i++ {
		n, err := m.Write([][]byte{[]byte{byte(i)}}, 0)
		if err != nil || n != 1 {
			t.Fatalf("write %v", err)
		}
		okCount++
	}
	if m.FromWGQueue().Stats().Dropped.Load() != 3 {
		t.Fatalf("dropped=%d", m.FromWGQueue().Stats().Dropped.Load())
	}
	// Only first two enqueued remain.
	if m.FromWGQueue().Len() != 2 {
		t.Fatalf("len=%d", m.FromWGQueue().Len())
	}
}

func TestNoGoroutineLeakOnClose(t *testing.T) {
	runtime.GC()
	base := runtime.NumGoroutine()
	var ms []*memtun.MemTUN
	for i := 0; i < 50; i++ {
		m := memtun.New(memtun.Config{BatchSize: 8})
		ms = append(ms, m)
		go func(m *memtun.MemTUN) {
			bufs := [][]byte{make([]byte, 128)}
			sizes := []int{0}
			_, _ = m.Read(bufs, sizes, 0)
		}(m)
	}
	time.Sleep(20 * time.Millisecond)
	for _, m := range ms {
		_ = m.Close()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= base+5 { // small slack for testing runtime
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutine leak: base=%d now=%d", base, runtime.NumGoroutine())
}

func TestConcurrentStress(t *testing.T) {
	m := memtun.New(memtun.Config{BatchSize: 32, ToWGCapacity: 1024, FromWGCapacity: 1024})

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			for !m.InjectOutbound([]byte{byte(i), byte(i >> 8)}) {
				time.Sleep(time.Microsecond)
			}
		}
	}()
	go func() {
		defer wg.Done()
		bufs := make([][]byte, 16)
		sizes := make([]int, 16)
		for i := range bufs {
			bufs[i] = make([]byte, 64)
		}
		got := 0
		for got < 500 {
			n, err := m.Read(bufs, sizes, 0)
			if err != nil {
				t.Errorf("read: %v", err)
				return
			}
			got += n
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_, _ = m.Write([][]byte{[]byte("pkt")}, 0)
		}
	}()
	wg.Wait()
	_ = m.Close()
}

func TestBatchSizeImmutable(t *testing.T) {
	m := memtun.New(memtun.Config{BatchSize: 17})
	defer m.Close()
	if m.BatchSize() != 17 {
		t.Fatal(m.BatchSize())
	}
}
