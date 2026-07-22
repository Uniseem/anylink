package buildinfo_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/buildinfo"
)

func TestWriteVersion(t *testing.T) {
	var buf bytes.Buffer
	if err := buildinfo.WriteVersion(&buf, "wiremesh-control"); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	for _, want := range []string{"wiremesh-control", "schema="} {
		if !strings.Contains(s, want) {
			t.Fatalf("%q missing %q", s, want)
		}
	}
}

func TestIsDevDefault(t *testing.T) {
	if !buildinfo.IsDev() {
		t.Fatal("default build should be dev")
	}
}
