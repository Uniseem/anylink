package controlserver

import (
	"testing"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

func TestHeartbeatResponseDoesNotBypassOperationWait(t *testing.T) {
	node := &domain.Node{
		ID: "node-a", State: domain.NodeOnlineLinked,
		DesiredConfigVersion: 2, AppliedConfigVersion: 1,
	}
	out := heartbeatResponse(node, &domain.ConfigCommand{Action: domain.ConfigCmdNone})
	if _, ok := out["config_command"]; ok {
		t.Fatal("waiting operation must not fall back to an immediate config apply")
	}
	if _, ok := out["desired_config"]; ok {
		t.Fatal("waiting operation must not expose legacy immediate-apply config")
	}
}

func TestHeartbeatResponseIncludesAuthorizedCommand(t *testing.T) {
	node := &domain.Node{ID: "node-a", State: domain.NodeOnlineUnlinked, DesiredConfigVersion: 1}
	cmd := &domain.ConfigCommand{Action: domain.ConfigCmdApply, ConfigVersion: 1}
	out := heartbeatResponse(node, cmd)
	if got, ok := out["config_command"]; !ok || got != cmd {
		t.Fatalf("config_command=%v present=%v", got, ok)
	}
}
