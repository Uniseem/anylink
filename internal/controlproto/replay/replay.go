// Package replay helps controllers enforce stop-and-wait uplink seq (§8.8.1 / T07).
package replay

import "errors"

var (
	ErrStale        = errors.New("replay: stale seq")
	ErrGap          = errors.New("replay: seq gap")
	ErrHashMismatch = errors.New("replay: same seq different hash")
)

// Tracker is durable last_acked state for one source node (in-memory for T07 tests).
type Tracker struct {
	LastAckedSeq  uint64
	LastAckedHash string
}

// Decision is how the controller should respond.
type Decision int

const (
	Accept Decision = iota
	ReACK
	RejectStale
	RejectGap
	RejectHashConflict
)

// Observe applies §8.8.1 controller rules. On Accept, caller must durable-commit
// then Send ACK; this method does not mutate until CommitAccept.
func (t *Tracker) Observe(seq uint64, hash string) Decision {
	expected := t.LastAckedSeq + 1
	if seq == expected {
		return Accept
	}
	if seq == t.LastAckedSeq {
		if hash == t.LastAckedHash {
			return ReACK
		}
		return RejectHashConflict
	}
	if seq < t.LastAckedSeq {
		return RejectStale
	}
	if seq > expected {
		return RejectGap
	}
	return RejectStale
}

// CommitAccept updates durable ack cursor after business+seq commit.
func (t *Tracker) CommitAccept(seq uint64, hash string) error {
	if seq != t.LastAckedSeq+1 {
		return ErrGap
	}
	t.LastAckedSeq = seq
	t.LastAckedHash = hash
	return nil
}

func (d Decision) Error() error {
	switch d {
	case RejectStale:
		return ErrStale
	case RejectGap:
		return ErrGap
	case RejectHashConflict:
		return ErrHashMismatch
	default:
		return nil
	}
}
