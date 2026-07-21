// Package relay validates control path forwarding without re-serializing frames (§8.6 / T07).
package relay

import (
	"errors"
	"fmt"
)

var (
	ErrBadPath        = errors.New("relay: bad path")
	ErrNotOnPath      = errors.New("relay: self not on path")
	ErrPathDuplicate  = errors.New("relay: path node duplicate")
	ErrWrongPrevHop   = errors.New("relay: TLS prev hop mismatch")
	ErrWrongNextHop   = errors.New("relay: next hop not authorized child")
	ErrWrongFirstHop  = errors.New("relay: first-hop child mismatch")
	ErrUnauthorizedSrc = errors.New("relay: unauthorized upstream source")
)

// DownContext is what an intermediate/target node needs to validate a downlink envelope path.
type DownContext struct {
	ControllerID uint64
	SelfID       uint64
	TLSPrevHop   uint64 // certificate node_id of immediate previous hop
	// IsAuthorizedChild reports whether next is an active/pending control child (or deletion-capable).
	IsAuthorizedChild func(next uint64) bool
}

// ValidateDownPath implements §8.6 downlink checks (signature verified separately).
func ValidateDownPath(path []uint64, ctx DownContext) (isTarget bool, next uint64, err error) {
	if len(path) == 0 {
		return false, 0, ErrBadPath
	}
	if path[0] != ctx.ControllerID {
		return false, 0, fmt.Errorf("%w: path[0] not controller", ErrBadPath)
	}
	seen := map[uint64]struct{}{}
	idx := -1
	for i, id := range path {
		if _, ok := seen[id]; ok {
			return false, 0, ErrPathDuplicate
		}
		seen[id] = struct{}{}
		if id == ctx.SelfID {
			idx = i
		}
	}
	if idx < 0 {
		return false, 0, ErrNotOnPath
	}
	if idx > 0 && path[idx-1] != ctx.TLSPrevHop {
		return false, 0, ErrWrongPrevHop
	}
	if idx == len(path)-1 {
		return true, 0, nil
	}
	next = path[idx+1]
	if ctx.IsAuthorizedChild == nil || !ctx.IsAuthorizedChild(next) {
		return false, 0, ErrWrongNextHop
	}
	return false, next, nil
}

// UpstreamAuth is one authorized_upstream_sources row.
type UpstreamAuth struct {
	SrcNodeID       uint64
	FirstHopChildID uint64
}

// UpContext validates an uplink path at a relay (§8.6.1).
type UpContext struct {
	ControllerID uint64
	SelfID       uint64
	ControlParent uint64
	TLSChildID   uint64 // immediate TLS child that delivered the frame
	Auth         map[uint64]UpstreamAuth // by src_node_id
}

// ValidateUpPath implements §8.6.1 (signature verified separately).
func ValidateUpPath(srcNodeID uint64, path []uint64, ctx UpContext) error {
	auth, ok := ctx.Auth[srcNodeID]
	if !ok {
		return ErrUnauthorizedSrc
	}
	if len(path) < 2 {
		return ErrBadPath
	}
	if path[0] != srcNodeID {
		return fmt.Errorf("%w: path[0]!=src", ErrBadPath)
	}
	if path[len(path)-1] != ctx.ControllerID {
		return fmt.Errorf("%w: path end != controller", ErrBadPath)
	}
	seen := map[uint64]struct{}{}
	idx := -1
	for i, id := range path {
		if _, ok := seen[id]; ok {
			return ErrPathDuplicate
		}
		seen[id] = struct{}{}
		if id == ctx.SelfID {
			idx = i
		}
	}
	if idx < 0 {
		return ErrNotOnPath
	}
	if idx == 0 {
		return fmt.Errorf("%w: relay cannot be source", ErrBadPath)
	}
	if path[idx-1] != ctx.TLSChildID {
		return ErrWrongPrevHop
	}
	if path[idx-1] != auth.FirstHopChildID && idx == 1 {
		// first hop after source must equal authorized first-hop child when self is that child
	}
	// §8.6.1.5: TLS child == path prev == authorized first-hop when self is the first relay
	if idx == 1 && ctx.TLSChildID != auth.FirstHopChildID {
		return ErrWrongFirstHop
	}
	if idx == 1 && path[idx-1] != auth.FirstHopChildID {
		return ErrWrongFirstHop
	}
	if idx < len(path)-1 && path[idx+1] != ctx.ControlParent {
		return fmt.Errorf("%w: next != control parent", ErrBadPath)
	}
	return nil
}

// ForwardRaw returns the same slice — relays must not re-serialize (§8.5).
func ForwardRaw(frameBytes []byte) []byte {
	return frameBytes
}
