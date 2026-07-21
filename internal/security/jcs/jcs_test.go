package jcs_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"anylink/internal/security/jcs"
)

type goldenCase struct {
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	InputJSON string          `json:"input_json"`
	Canonical string          `json:"canonical"`
}

func TestGoldenVectors(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "testdata", "golden", "jcs")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ent := range ents {
		if ent.IsDir() || filepath.Ext(ent.Name()) != ".json" {
			continue
		}
		count++
		path := filepath.Join(dir, ent.Name())
		t.Run(ent.Name(), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var gc goldenCase
			if err := json.Unmarshal(raw, &gc); err != nil {
				t.Fatal(err)
			}
			input := []byte(gc.InputJSON)
			if gc.InputJSON == "" {
				input = gc.Input
			}
			got, err := jcs.Canonicalize(input)
			if err != nil {
				t.Fatalf("canonicalize: %v", err)
			}
			if string(got) != gc.Canonical {
				t.Fatalf("canonical mismatch\n got: %s\nwant: %s", got, gc.Canonical)
			}
		})
	}
	if count == 0 {
		t.Fatal("no jcs golden vectors found")
	}
}

func TestRejectDuplicateKey(t *testing.T) {
	_, err := jcs.Canonicalize([]byte(`{"a":1,"a":2}`))
	if !errors.Is(err, jcs.ErrDuplicateKey) {
		t.Fatalf("got %v, want ErrDuplicateKey", err)
	}
}

func TestRejectUnsafeInteger(t *testing.T) {
	_, err := jcs.Canonicalize([]byte(`{"n":9007199254740992}`))
	if !errors.Is(err, jcs.ErrUnsafeInteger) {
		t.Fatalf("got %v, want ErrUnsafeInteger", err)
	}
}
