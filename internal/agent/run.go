package agent

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// RunConfig configures the agent main loop.
type RunConfig struct {
	DataDir           string
	HeartbeatInterval time.Duration
	BaseContext       context.Context
	WGApplier         *ConfigApplier
}

// Run starts heartbeat loop with process lock and config recovery (§16).
func Run(cfg RunConfig) error {
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	lock, err := AcquireLock(root)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	mat, err := LoadMaterial(root)
	if err != nil {
		return err
	}
	store := NewConfigStore(root)
	client, err := NewClient(mat)
	if err != nil {
		return err
	}
	applier := cfg.WGApplier
	if applier == nil {
		applier, err = newDefaultConfigApplier()
		if err != nil {
			return err
		}
	}
	runner := &TransactionRunner{Store: store, Applier: applier, Root: root}
	if err := runner.Recover(); err != nil {
		return err
	}
	interval := cfg.HeartbeatInterval
	if interval <= 0 {
		interval = DefaultHeartbeatInterval
	}
	ctx := cfg.BaseContext
	if ctx == nil {
		ctx = context.Background()
	}
	tick := func() error {
		applied, err := store.ActiveVersion()
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "agent: ActiveVersion:", err)
		}
		phase, txVer, opID := runner.CurrentPhase()
		resp, err := client.Heartbeat(HeartbeatRequest{
			AppliedConfigVersion: applied,
			TransactionPhase:     phase,
			TransactionVersion:   txVer,
			OperationID:          opID,
			LinkHandshakes:       CollectLinkHandshakes(root, applier),
		})
		if err != nil {
			return err
		}
		cmd := resp.ConfigCommand
		if cmd == nil && resp.DesiredConfigVersion > applied && len(resp.DesiredConfig) > 0 {
			cmd = &domain.ConfigCommand{
				Action: domain.ConfigCmdApply, ConfigVersion: resp.DesiredConfigVersion,
				DesiredConfig: resp.DesiredConfig,
			}
		}
		if cmd != nil && cmd.Action != domain.ConfigCmdNone {
			if err := runner.HandleCommand(cmd); err != nil {
				return err
			}
		}
		if mat, err := LoadMaterial(root); err == nil && len(mat.Identity.ControllerEndpoints) > 0 {
			client.ReloadEndpoints(mat.Identity.ControllerEndpoints)
		}
		return nil
	}
	// Controller may be briefly unreachable at boot; keep retrying like the loop.
	if err := tick(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err.Error())
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if err := tick(); err != nil {
				_, _ = fmt.Fprintln(os.Stderr, err.Error())
			}
		}
	}
}
