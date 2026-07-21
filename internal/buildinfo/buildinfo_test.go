package buildinfo

import (
	"bytes"
	"strings"
	"testing"
)

func TestWriteVersionFields(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteVersion(&buf, "anylink"); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	required := []string{
		"anylink version ",
		"commit: ",
		"build_time: ",
		"protocol: 1-1",
		"config_schema: 1-1",
		"local_state_schema: 1-1",
		"controller_db_schema: 1-1",
	}
	for _, s := range required {
		if !strings.Contains(out, s) {
			t.Fatalf("missing %q in:\n%s", s, out)
		}
	}
	// Must not leak absolute paths or usernames (§30.3).
	forbidden := []string{`C:\`, `/Users/`, `/home/`}
	for _, s := range forbidden {
		if strings.Contains(out, s) {
			t.Fatalf("version output leaked path fragment %q:\n%s", s, out)
		}
	}
}

func TestCurrentConstants(t *testing.T) {
	i := Current("anylink-sign")
	if i.ProtocolMin != 1 || i.ProtocolMax != 1 {
		t.Fatalf("protocol range: %+v", i)
	}
	if i.ConfigSchemaMin != 1 || i.ControllerDBSchemaTo != 1 {
		t.Fatalf("schema ranges: %+v", i)
	}
}
