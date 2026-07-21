package spec_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func specDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(file)
}

func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Clean(filepath.Join(specDir(t), ".."))
}

func TestSection41FilesExist(t *testing.T) {
	root := repoRoot(t)
	required := []string{
		"spec/node-config.schema.json",
		"spec/compiled-semantics.schema.json",
		"spec/down-envelope.schema.json",
		"spec/up-envelope.schema.json",
		"spec/heartbeat.schema.json",
		"spec/join-bundle.schema.json",
		"spec/join-ticket.schema.json",
		"spec/release-manifest.schema.json",
		"spec/openapi.yaml",
		"spec/sql/0001_init.sql",
		"spec/protocol/message-types.json",
		"spec/errors.json",
	}
	for _, rel := range required {
		path := filepath.Join(root, filepath.FromSlash(rel))
		st, err := os.Stat(path)
		if err != nil || st.IsDir() || st.Size() == 0 {
			t.Fatalf("missing or empty §41 file %s: %v", rel, err)
		}
	}
	for _, dir := range []string{
		"testdata/golden/jcs",
		"testdata/golden/signatures",
		"testdata/golden/topologies",
	} {
		ents, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil || len(ents) == 0 {
			t.Fatalf("golden dir %s empty or missing: %v", dir, err)
		}
	}
}

func TestInitSQLEmptyDB(t *testing.T) {
	root := repoRoot(t)
	sqlBytes, err := os.ReadFile(filepath.Join(root, "spec", "sql", "0001_init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:anylink-t00-init?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(sqlBytes)); err != nil {
		t.Fatalf("apply 0001_init.sql: %v", err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}

	requiredTables := []string{
		"settings", "nodes", "address_allocations", "links", "policies",
		"epochs", "epoch_participants", "node_configs", "join_tokens",
		"operations", "provisioning_sessions", "commands", "command_results",
		"node_upstream_state", "releases", "asset_blobs", "release_assets",
	}
	for _, name := range requiredTables {
		var n int
		err := db.QueryRow(
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name,
		).Scan(&n)
		if err != nil || n != 1 {
			t.Fatalf("table %s missing: count=%d err=%v", name, n, err)
		}
	}
}

func TestErrorsJSONShape(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "spec", "errors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Errors []struct {
			Code        string `json:"code"`
			HTTPStatus  int    `json:"http_status"`
			Retryable   bool   `json:"retryable"`
			AllowDetail bool   `json:"allow_detail"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	need := map[string]bool{
		"not_implemented":          true,
		"revision_conflict":        true,
		"clock_out_of_range":       true,
		"unsupported_command_type": true,
		"invalid_upstream_path":    true,
	}
	for _, e := range doc.Errors {
		if e.Code == "" || e.HTTPStatus == 0 {
			t.Fatalf("invalid error entry: %+v", e)
		}
		delete(need, e.Code)
	}
	if len(need) > 0 {
		t.Fatalf("missing error codes: %v", need)
	}
}

func TestMessageTypesFixedIDs(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "spec", "protocol", "message-types.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		FrameTypes []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"frame_types"`
		Commands []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"downlink_command_types"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	seen := map[int]string{}
	for _, f := range doc.FrameTypes {
		if prev, ok := seen[f.ID]; ok {
			t.Fatalf("duplicate frame id %d: %s and %s", f.ID, prev, f.Name)
		}
		seen[f.ID] = f.Name
	}
	if !strings.Contains(string(raw), `"UP_ENVELOPE"`) {
		t.Fatal("expected §32 name UP_ENVELOPE")
	}
	if len(doc.Commands) < 16 {
		t.Fatalf("expected 16 downlink commands, got %d", len(doc.Commands))
	}
}
