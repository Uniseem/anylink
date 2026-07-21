// Package operations implements secondary-link and endpoint operations (T12 / §4 / §6.9).
package operations

import (
	"errors"
	"fmt"
	"sync"
)

var (
	ErrLinkReferenced    = errors.New("operations: link still referenced by business FIB")
	ErrProbeFailed       = errors.New("operations: link/endpoint probe failed")
	ErrUnknownLink       = errors.New("operations: unknown link")
	ErrNotSecondary      = errors.New("operations: not a secondary link")
	ErrEndpointUnchanged = errors.New("operations: endpoint unchanged")
)

// LinkKind distinguishes control vs secondary physical links.
type LinkKind string

const (
	KindControl   LinkKind = "control"
	KindSecondary LinkKind = "secondary"
)

// Link is a physical adjacency tracked by the controller operation layer.
type Link struct {
	ID               uint64
	Kind             LinkKind
	ListenerNodeID   uint64
	InitiatorNodeID  uint64
	EndpointHost     string
	WGEndpointPort   int
	MgmtEndpointPort int // control only
	State            string
	BusinessRefCount int // FIB/policy references; secondary starts at 0
}

// EndpointUpdate is a make-before-break parent endpoint change (§4.5 / gate).
type EndpointUpdate struct {
	LinkID   uint64
	OldHost  string
	OldPort  int
	NewHost  string
	NewPort  int
	ProbedOK bool
	Applied  bool
}

// ProbeFunc simulates LinkProbe / endpoint probe success.
type ProbeFunc func(host string, port int) error

// Store is an in-memory operation kernel for T12 gates (no auto-FIB / no failover).
type Store struct {
	mu     sync.Mutex
	links  map[uint64]*Link
	nextID uint64
	Probe  ProbeFunc
}

func NewStore() *Store {
	return &Store{
		links:  map[uint64]*Link{},
		nextID: 1,
		Probe:  func(string, int) error { return nil },
	}
}

// AddSecondaryLink creates a secondary link after successful one-hop probe.
// New secondary links MUST have BusinessRefCount=0 (strict idle, §6.9).
func (s *Store) AddSecondaryLink(listener, initiator uint64, host string, wgPort int) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.Probe(host, wgPort); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrProbeFailed, err)
	}
	id := s.nextID
	s.nextID++
	l := &Link{
		ID: id, Kind: KindSecondary,
		ListenerNodeID: listener, InitiatorNodeID: initiator,
		EndpointHost: host, WGEndpointPort: wgPort,
		State: "active", BusinessRefCount: 0,
	}
	s.links[id] = l
	cp := *l
	return &cp, nil
}

// RemoveSecondaryLink deletes a secondary link only when unreferenced.
func (s *Store) RemoveSecondaryLink(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	if !ok {
		return ErrUnknownLink
	}
	if l.Kind != KindSecondary {
		return ErrNotSecondary
	}
	if l.BusinessRefCount > 0 {
		return fmt.Errorf("%w: link=%d refs=%d", ErrLinkReferenced, id, l.BusinessRefCount)
	}
	delete(s.links, id)
	return nil
}

// AddBusinessRef increments FIB/policy reference count (never auto-added by AddSecondaryLink).
func (s *Store) AddBusinessRef(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	if !ok {
		return ErrUnknownLink
	}
	l.BusinessRefCount++
	return nil
}

// Get returns a copy of the link.
func (s *Store) Get(id uint64) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[id]
	if !ok {
		return nil, ErrUnknownLink
	}
	cp := *l
	return &cp, nil
}

// BeginEndpointUpdate prepares make-before-break: probe new endpoint first; keep old until apply.
func (s *Store) BeginEndpointUpdate(linkID uint64, newHost string, newPort int) (*EndpointUpdate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[linkID]
	if !ok {
		return nil, ErrUnknownLink
	}
	if l.EndpointHost == newHost && l.WGEndpointPort == newPort {
		return nil, ErrEndpointUnchanged
	}
	upd := &EndpointUpdate{
		LinkID:  linkID,
		OldHost: l.EndpointHost, OldPort: l.WGEndpointPort,
		NewHost: newHost, NewPort: newPort,
	}
	if err := s.Probe(newHost, newPort); err != nil {
		upd.ProbedOK = false
		return upd, fmt.Errorf("%w: %v", ErrProbeFailed, err)
	}
	upd.ProbedOK = true
	return upd, nil
}

// ApplyEndpointUpdate switches to the new endpoint after probe success.
func (s *Store) ApplyEndpointUpdate(upd *EndpointUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if upd == nil || !upd.ProbedOK {
		return ErrProbeFailed
	}
	l, ok := s.links[upd.LinkID]
	if !ok {
		return ErrUnknownLink
	}
	l.EndpointHost = upd.NewHost
	l.WGEndpointPort = upd.NewPort
	upd.Applied = true
	return nil
}

// RollbackEndpointUpdate restores the old endpoint after a failed switch attempt.
func (s *Store) RollbackEndpointUpdate(upd *EndpointUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if upd == nil {
		return errors.New("operations: nil update")
	}
	l, ok := s.links[upd.LinkID]
	if !ok {
		return ErrUnknownLink
	}
	l.EndpointHost = upd.OldHost
	l.WGEndpointPort = upd.OldPort
	upd.Applied = false
	return nil
}
