package compiler

import (
	"fmt"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// ValidateMixedStatePrefixes simulates every ACTIVATE prefix with old/new config mix (§15.2).
func ValidateMixedStatePrefixes(
	order []domain.NodeID,
	oldConfigs map[domain.NodeID]*domain.DesiredConfig,
	newConfigs map[domain.NodeID]*domain.DesiredConfig,
	links map[domain.PhysicalLinkID]domain.PhysicalLink,
	networks []NetworkSpec,
	nodes map[domain.NodeID]domain.Node,
) error {
	var views []networkView
	for _, ns := range networks {
		v, err := buildNetworkView(ns, links, nodes)
		if err != nil {
			return err
		}
		views = append(views, v)
	}
	if len(order) == 0 {
		return ValidateTraces(SimulateAllPairs(newConfigs, links, views))
	}
	for i := 1; i <= len(order); i++ {
		merged := mergeConfigMaps(oldConfigs, newConfigs, order[:i])
		traces := SimulateAllPairs(merged, links, views)
		if err := ValidateTraces(traces); err != nil {
			return fmt.Errorf("compiler: mixed-state prefix %d: %w", i, err)
		}
	}
	return nil
}

func mergeConfigMaps(old, neu map[domain.NodeID]*domain.DesiredConfig, activated []domain.NodeID) map[domain.NodeID]*domain.DesiredConfig {
	out := map[domain.NodeID]*domain.DesiredConfig{}
	for id, cfg := range old {
		out[id] = cfg
	}
	for _, id := range activated {
		if cfg, ok := neu[id]; ok {
			out[id] = cfg
		}
	}
	return out
}
