// Package runtime holds the Agent atomic runtime pointer and Transition view (T10 / §14.7 / §31.6).
package runtime

import (
	"sync/atomic"

	"anylink/internal/agent/journal"
	"anylink/internal/route/model"
)

// Config is an immutable loaded NodeConfig semantics handle for the data plane.
type Config struct {
	Version      uint64
	Epoch        uint64
	SemanticHash string
	ArtifactHash string
	FIB          *model.ImmutableFIB
}

// Transition is the activated mixed resource view (§14.7).
type Transition struct {
	Old *Config
	New *Config
}

// Runtime is what the dataplane reads via atomic pointer.
type Runtime struct {
	ConfigVersion uint64
	Epoch         uint64
	Phase         journal.Phase
	FIB           *model.ImmutableFIB
	// Transition non-nil while activated/committed-cleanup.
	Transition *Transition
}

// Store is the Agent-side durable+memory coordinator for epoch commands.
type Store struct {
	Journal *journal.Store
	ptr     atomic.Pointer[Runtime]
}

func (s *Store) Load() *Runtime { return s.ptr.Load() }

func (s *Store) store(r *Runtime) { s.ptr.Store(r) }

// BootRecover restores memory from journal (§15.4).
func (s *Store) BootRecover(active, prepared, neu *Config, transition *Transition) error {
	tx, err := s.Journal.Load()
	if err != nil {
		return err
	}
	act := journal.Recover(tx)
	switch act.Phase {
	case journal.PhaseIdle:
		if active == nil {
			s.store(&Runtime{Phase: journal.PhaseIdle})
			return nil
		}
		s.store(&Runtime{
			ConfigVersion: active.Version, Epoch: active.Epoch, Phase: journal.PhaseIdle, FIB: active.FIB,
		})
	case journal.PhasePrepared:
		s.store(&Runtime{
			ConfigVersion: active.Version, Epoch: active.Epoch, Phase: journal.PhasePrepared, FIB: active.FIB,
		})
	case journal.PhaseActivated:
		s.store(&Runtime{
			ConfigVersion: neu.Version, Epoch: neu.Epoch, Phase: journal.PhaseActivated,
			FIB: neu.FIB, Transition: transition,
		})
	case journal.PhaseRollingBack:
		s.store(&Runtime{
			ConfigVersion: active.Version, Epoch: active.Epoch, Phase: journal.PhaseRollingBack, FIB: active.FIB,
		})
	case journal.PhaseCommitted:
		s.store(&Runtime{
			ConfigVersion: neu.Version, Epoch: neu.Epoch, Phase: journal.PhaseCommitted, FIB: neu.FIB,
		})
	}
	return nil
}

// Prepare writes phase=prepared then keeps Old FIB in memory (§14.6).
func (s *Store) Prepare(tx journal.Transaction, old *Config) error {
	tx.Phase = journal.PhasePrepared
	if err := s.Journal.Save(tx); err != nil {
		return err
	}
	s.store(&Runtime{
		ConfigVersion: old.Version, Epoch: old.Epoch, Phase: journal.PhasePrepared, FIB: old.FIB,
	})
	return nil
}

// Activate journals phase=activated BEFORE switching memory (§14.7).
func (s *Store) Activate(tx journal.Transaction, old, neu *Config) error {
	cur := s.Load()
	if cur == nil || cur.Phase != journal.PhasePrepared {
		return errPhase("activate requires prepared")
	}
	tx.Phase = journal.PhaseActivated
	if err := s.Journal.Save(tx); err != nil {
		return err
	}
	// Crash window: durable activated, memory not yet switched — BootRecover loads Transition.
	tr := &Transition{Old: old, New: neu}
	s.store(&Runtime{
		ConfigVersion: neu.Version, Epoch: neu.Epoch, Phase: journal.PhaseActivated,
		FIB: neu.FIB, Transition: tr,
	})
	return nil
}

// Rollback restores OldConfig after journaling rolling_back (§14.9).
func (s *Store) Rollback(tx journal.Transaction, old *Config) error {
	tx.Phase = journal.PhaseRollingBack
	if err := s.Journal.Save(tx); err != nil {
		return err
	}
	s.store(&Runtime{
		ConfigVersion: old.Version, Epoch: old.Epoch, Phase: journal.PhaseRollingBack, FIB: old.FIB,
	})
	if err := s.Journal.Clear(); err != nil {
		return err
	}
	s.store(&Runtime{
		ConfigVersion: old.Version, Epoch: old.Epoch, Phase: journal.PhaseIdle, FIB: old.FIB,
	})
	return nil
}

// Commit journals committed then clears to idle after cleanup (§14.10 subset).
func (s *Store) Commit(tx journal.Transaction, neu *Config) error {
	tx.Phase = journal.PhaseCommitted
	if err := s.Journal.Save(tx); err != nil {
		return err
	}
	s.store(&Runtime{
		ConfigVersion: neu.Version, Epoch: neu.Epoch, Phase: journal.PhaseCommitted, FIB: neu.FIB,
	})
	if err := s.Journal.Clear(); err != nil {
		return err
	}
	s.store(&Runtime{
		ConfigVersion: neu.Version, Epoch: neu.Epoch, Phase: journal.PhaseIdle, FIB: neu.FIB,
	})
	return nil
}

type phaseError string

func (e phaseError) Error() string { return string(e) }
func errPhase(s string) error      { return phaseError(s) }
