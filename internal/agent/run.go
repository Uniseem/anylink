package agent

import (
	"context"
	"fmt"
	"os"
	"time"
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
	if err := store.RecoverIncomplete(); err != nil {
		return err
	}
	client, err := NewClient(mat)
	if err != nil {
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
		applied, _ := store.ActiveVersion()
		resp, err := client.Heartbeat(applied)
		if err != nil {
			return err
		}
		if resp.DesiredConfigVersion > applied && len(resp.DesiredConfig) > 0 {
			applier, err := cfg.WGApplier, error(nil)
			if applier == nil {
				applier, err = newDefaultConfigApplier()
			}
			if err != nil {
				return err
			}
			if err := store.StageVersion(resp.DesiredConfigVersion, resp.DesiredConfig); err != nil {
				return err
			}
			if err := applier.ApplyDesired(resp.DesiredConfig, root); err != nil {
				return err
			}
			if err := store.PromoteActive(resp.DesiredConfigVersion); err != nil {
				return err
			}
		}
		return nil
	}
	if err := tick(); err != nil {
		return err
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
