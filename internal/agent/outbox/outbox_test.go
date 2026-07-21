package outbox_test

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"anylink/internal/agent/outbox"
)

type memXport struct {
	sent [][]byte
	fail bool
}

func (m *memXport) Send(b []byte) error {
	if m.fail {
		return errors.New("send fail")
	}
	m.sent = append(m.sent, append([]byte(nil), b...))
	return nil
}

func TestStopAndWait(t *testing.T) {
	db, err := outbox.Open(filepath.Join(t.TempDir(), "outbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	s1, err := db.Enqueue("config_prepared", []byte(`{"seq":1}`))
	if err != nil || s1 != 1 {
		t.Fatalf("%d %v", s1, err)
	}
	s2, err := db.Enqueue("config_activated", []byte(`{"seq":2}`))
	if err != nil || s2 != 2 {
		t.Fatalf("%d %v", s2, err)
	}
	head, err := db.Peek()
	if err != nil || head.Seq != 1 {
		t.Fatalf("%+v %v", head, err)
	}
	if err := db.Ack(2); err == nil {
		t.Fatal("must not ack non-head")
	}
	x := &memXport{}
	sender := &outbox.Sender{DB: db, Xport: x}
	if err := sender.Tick(); err != nil {
		t.Fatal(err)
	}
	if err := sender.Tick(); err != nil {
		t.Fatal(err)
	}
	if len(x.sent) != 2 || !bytes.Equal(x.sent[0], x.sent[1]) {
		t.Fatalf("retries must resend identical bytes: %v", x.sent)
	}
	if err := sender.OnAck(1); err != nil {
		t.Fatal(err)
	}
	head, err = db.Peek()
	if err != nil || head == nil || head.Seq != 2 {
		t.Fatalf("%+v", head)
	}
	x.sent = nil
	if err := sender.Tick(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(x.sent[0], []byte(`{"seq":2}`)) {
		t.Fatalf("%q", x.sent[0])
	}
}

func TestEnqueueFaultNoSeqAdvance(t *testing.T) {
	db, err := outbox.Open(filepath.Join(t.TempDir(), "outbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	boom := errors.New("pre-commit")
	_, err = db.EnqueueWithFault("t", []byte("abc"), func() error { return boom })
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	n, err := db.Depth()
	if err != nil || n != 0 {
		t.Fatalf("depth=%d err=%v", n, err)
	}
	seq, err := db.Enqueue("t", []byte("abc"))
	if err != nil || seq != 1 {
		t.Fatalf("next_seq must remain 1, got %d %v", seq, err)
	}
}
