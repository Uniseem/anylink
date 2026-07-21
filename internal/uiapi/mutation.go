package uiapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"sync"

	"github.com/google/uuid"
)

var (
	ErrRevisionConflict           = errors.New("revision_conflict")
	ErrIdempotencyPayloadMismatch = errors.New("idempotency_payload_mismatch")
	ifMatchRe                     = regexp.MustCompile(`^"?snapshot-([0-9]+)"?$`)
)

// Operation is an async UI mutation (§18.4).
type Operation struct {
	ID                   string `json:"operation_id"`
	State                string `json:"state"`
	BaseSnapshotRevision uint64 `json:"base_snapshot_revision"`
	Kind                 string `json:"kind,omitempty"`
}

type idempotencyRecord struct {
	bodyHash string
	op       Operation
}

// MutationKernel tracks snapshot revision, idempotency, and operations.
// It is an API adapter over controller services — no compiler/routing logic.
type MutationKernel struct {
	mu         sync.Mutex
	revision   uint64
	ops        map[string]Operation
	idempotent map[string]idempotencyRecord
}

func NewMutationKernel(revision uint64) *MutationKernel {
	return &MutationKernel{
		revision:   revision,
		ops:        map[string]Operation{},
		idempotent: map[string]idempotencyRecord{},
	}
}

func (k *MutationKernel) SnapshotRevision() uint64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.revision
}

func (k *MutationKernel) GetOperation(id string) (Operation, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	op, ok := k.ops[id]
	return op, ok
}

// BeginMutation validates If-Match / body revision / Idempotency-Key and returns
// an existing or new Operation (202). created is true only on first acceptance.
func (k *MutationKernel) BeginMutation(r *http.Request, body []byte, bodyRevision uint64, kind string) (Operation, bool, error) {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		return Operation{}, false, fmt.Errorf("missing Idempotency-Key")
	}
	if _, err := uuid.Parse(key); err != nil {
		return Operation{}, false, fmt.Errorf("invalid Idempotency-Key")
	}
	match := r.Header.Get("If-Match")
	rev, err := parseIfMatch(match)
	if err != nil {
		return Operation{}, false, ErrRevisionConflict
	}
	if rev != bodyRevision {
		return Operation{}, false, ErrRevisionConflict
	}

	bodyHash := hashBody(body)
	k.mu.Lock()
	defer k.mu.Unlock()
	if rev != k.revision {
		return Operation{}, false, ErrRevisionConflict
	}
	if prev, ok := k.idempotent[key]; ok {
		if prev.bodyHash != bodyHash {
			return Operation{}, false, ErrIdempotencyPayloadMismatch
		}
		return prev.op, false, nil
	}
	op := Operation{
		ID:                   uuid.NewString(),
		State:                "preparing",
		BaseSnapshotRevision: k.revision,
		Kind:                 kind,
	}
	k.ops[op.ID] = op
	k.idempotent[key] = idempotencyRecord{bodyHash: bodyHash, op: op}
	return op, true, nil
}

func parseIfMatch(v string) (uint64, error) {
	m := ifMatchRe.FindStringSubmatch(v)
	if m == nil {
		return 0, ErrRevisionConflict
	}
	return strconv.ParseUint(m[1], 10, 64)
}

func hashBody(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// DecodeRevisionBody extracts base_snapshot_revision from a JSON object body.
func DecodeRevisionBody(body []byte) (uint64, error) {
	var tmp struct {
		BaseSnapshotRevision uint64 `json:"base_snapshot_revision"`
	}
	if err := json.Unmarshal(body, &tmp); err != nil {
		return 0, err
	}
	return tmp.BaseSnapshotRevision, nil
}
