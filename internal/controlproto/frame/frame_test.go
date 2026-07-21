package frame_test

import (
	"bytes"
	"testing"

	"anylink/internal/controlproto/frame"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	raw, err := frame.Encode(frame.Frame{Type: frame.TypePing, Body: []byte(`{"n":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	f, n, err := frame.Decode(raw)
	if err != nil || n != len(raw) || f.Type != frame.TypePing {
		t.Fatalf("%+v %d %v", f, n, err)
	}
}

func TestRejectsZeroAndOversize(t *testing.T) {
	_, err := frame.Encode(frame.Frame{Type: frame.TypeHello, Body: make([]byte, frame.MaxFrameSize)})
	if err != frame.ErrTooLarge {
		t.Fatalf("%v", err)
	}
	var z [4]byte
	_, _, err = frame.Decode(z[:])
	if err != frame.ErrZeroLength {
		t.Fatalf("%v", err)
	}
}

func TestUnknownType(t *testing.T) {
	_, err := frame.Encode(frame.Frame{Type: 99, Body: []byte("{}")})
	if err != frame.ErrUnknownType {
		t.Fatal(err)
	}
}

func TestReadWrite(t *testing.T) {
	var buf bytes.Buffer
	if err := frame.Write(&buf, frame.Frame{Type: frame.TypePong, Body: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	f, err := frame.Read(&buf)
	if err != nil || f.Type != frame.TypePong {
		t.Fatal(err)
	}
}
