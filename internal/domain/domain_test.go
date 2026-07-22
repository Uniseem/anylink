package domain_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func TestAPIEntitiesUseStableLowercaseJSONFields(t *testing.T) {
	raw, err := json.Marshal(domain.Node{ID: "node-a", Name: "a", State: domain.NodeOnlineUnlinked})
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"id":"node-a"`) || strings.Contains(text, `"ID"`) {
		t.Fatalf("unstable node wire format: %s", text)
	}
	linkRaw, err := json.Marshal(domain.PhysicalLink{ID: "link-a", Endpoint: domain.Endpoint{Host: "example.test", Port: 51820}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(linkRaw), `"initiator_node_id"`) || !strings.Contains(string(linkRaw), `"endpoint":{"host":"example.test","port":51820}`) {
		t.Fatalf("unstable link wire format: %s", linkRaw)
	}
}

func node(id string, transport string, state domain.NodeState) *domain.Node {
	return &domain.Node{
		ID: domain.NodeID(id), Name: id, TransportIP: transport,
		WGPublicKey: "aa", WGListenPort: 51820, State: state,
		CreatedAt: time.Now(),
	}
}

func TestParseNodeStates(t *testing.T) {
	for _, s := range []string{"pending", "online_unlinked", "deleted"} {
		if _, err := domain.ParseNodeState(s); err != nil {
			t.Fatal(s, err)
		}
	}
	if _, err := domain.ParseNodeState("bogus"); err == nil {
		t.Fatal("expected error")
	}
}

func TestCanonicalNodePair(t *testing.T) {
	k, err := domain.CanonicalNodePair("b", "a")
	if err != nil || string(k) != "a|b" {
		t.Fatalf("%v %v", k, err)
	}
	if _, err := domain.CanonicalNodePair("a", "a"); err == nil {
		t.Fatal("self pair")
	}
}

func TestValidateCreatePhysicalLinkDuplicate(t *testing.T) {
	sh := node("node-sh", "100.127.0.1/32", domain.NodeOnlineUnlinked)
	ix := node("node-ix", "100.127.0.2/32", domain.NodeOnlineUnlinked)
	live := []domain.PhysicalLink{{
		ID: "link-1", InitiatorNodeID: "node-sh", ListenerNodeID: "node-ix",
		Endpoint: domain.Endpoint{Host: "10.0.0.1", Port: 51820},
		State:    domain.LinkReadyUnused, CreatedAt: time.Now(),
	}}
	in := domain.CreatePhysicalLinkInput{
		InitiatorNodeID: "node-sh", ListenerNodeID: "node-ix",
		Endpoint: domain.Endpoint{Host: "10.0.0.2", Port: 51821},
	}
	err := domain.ValidateCreatePhysicalLink(in, sh, ix, live)
	if domain.ErrCode(err) != apperror.DuplicateLink {
		t.Fatalf("%v", err)
	}
}

func TestValidateRoleImmutable(t *testing.T) {
	link := domain.PhysicalLink{
		State:           domain.LinkReadyUnused,
		InitiatorNodeID: "a", ListenerNodeID: "b",
	}
	if err := domain.ValidateRoleImmutable(link, "b", "a"); domain.ErrCode(err) != apperror.RoleImmutable {
		t.Fatal(err)
	}
}

func TestValidateEndpoint(t *testing.T) {
	if err := domain.ValidateEndpoint(domain.Endpoint{Host: "203.0.113.1", Port: 51820}); err != nil {
		t.Fatal(err)
	}
	if domain.ErrCode(domain.ValidateEndpoint(domain.Endpoint{Port: 1})) != apperror.InvalidEndpoint {
		t.Fatal("host")
	}
	if domain.ErrCode(domain.ValidateEndpoint(domain.Endpoint{Host: "x", Port: 0})) != apperror.InvalidPort {
		t.Fatal("port")
	}
	for _, host := range []string{"0.0.0.0", "*.example.test", "bad_label.example", "-bad.example"} {
		if err := domain.ValidateEndpoint(domain.Endpoint{Host: host, Port: 51820}); err == nil {
			t.Fatalf("accepted invalid endpoint host %q", host)
		}
	}
}

func TestValidateTreeSelectionValidTree(t *testing.T) {
	res := domain.ValidateTreeSelection(domain.TreeSelectionInput{
		MemberNodeIDs: []domain.NodeID{"a", "b", "c", "d"},
		Edges: []domain.UndirectedEdge{
			{A: "a", B: "c"}, {A: "b", B: "c"}, {A: "c", B: "d"},
		},
	})
	if !res.OK {
		t.Fatalf("%+v", res)
	}
}

func TestValidateTreeSelectionCycle(t *testing.T) {
	res := domain.ValidateTreeSelection(domain.TreeSelectionInput{
		MemberNodeIDs: []domain.NodeID{"a", "b", "c"},
		Edges: []domain.UndirectedEdge{
			{A: "a", B: "b"}, {A: "b", B: "c"}, {A: "c", B: "a"},
		},
	})
	if res.OK || res.ErrorCode != apperror.NetworkCycle {
		t.Fatalf("%+v", res)
	}
	if len(res.Cycle) < 3 {
		t.Fatalf("cycle path: %v", res.Cycle)
	}
}

func TestValidateTreeSelectionDisconnected(t *testing.T) {
	res := domain.ValidateTreeSelection(domain.TreeSelectionInput{
		MemberNodeIDs: []domain.NodeID{"a", "b", "c"},
		Edges:         []domain.UndirectedEdge{{A: "a", B: "b"}},
	})
	if res.OK || res.ErrorCode != apperror.NetworkNotConnected {
		t.Fatalf("%+v", res)
	}
}

func TestCIDROverlap(t *testing.T) {
	ok, err := domain.CIDRsOverlap("10.200.0.0/24", "10.200.0.128/25")
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	ok, err = domain.CIDRsOverlap("10.200.0.0/24", "10.201.0.0/24")
	if err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestValidateOverlayMustBe32(t *testing.T) {
	if err := domain.ValidateOverlayIPMustBeHost("10.200.0.1/32", "10.200.0.0/24"); err != nil {
		t.Fatal(err)
	}
	if domain.ErrCode(domain.ValidateOverlayIPMustBeHost("10.200.0.0/24", "10.200.0.0/24")) == "" {
		t.Fatal("want error for /24 overlay")
	}
}

func TestPhysicalLinkPeerNode(t *testing.T) {
	l := domain.PhysicalLink{InitiatorNodeID: "a", ListenerNodeID: "b"}
	p, ok := l.PeerNode("a")
	if !ok || p != "b" {
		t.Fatal(p, ok)
	}
}

func TestBuildUndirectedEdgesFromLinks(t *testing.T) {
	members := map[domain.NodeID]struct{}{"a": {}, "b": {}, "c": {}}
	links := []domain.PhysicalLink{
		{ID: "l1", InitiatorNodeID: "a", ListenerNodeID: "b", State: domain.LinkReadyUnused},
		{ID: "l2", InitiatorNodeID: "b", ListenerNodeID: "c", State: domain.LinkReadyUnused},
	}
	edges, err := domain.BuildUndirectedEdgesFromLinks(members, links, []domain.PhysicalLinkID{"l1", "l2"})
	if err != nil || len(edges) != 2 {
		t.Fatalf("%v %v", edges, err)
	}
}

func TestOperationAndEndpointStatesParse(t *testing.T) {
	if _, err := domain.ParseOperationState("preparing"); err != nil {
		t.Fatal(err)
	}
	if _, err := domain.ParseControllerEndpointState("active_primary"); err != nil {
		t.Fatal(err)
	}
	if _, err := domain.ParsePhysicalLinkState("ready_unused"); err != nil {
		t.Fatal(err)
	}
}

func TestValidateLogicalNetworkCIDRRequiresCanonicalIPv4Pool(t *testing.T) {
	for _, cidr := range []string{"2001:db8::/64", "10.0.0.1/24", "10.0.0.0/31", "not-a-cidr"} {
		if err := domain.ValidateLogicalNetworkCIDR(cidr, nil); err == nil {
			t.Fatalf("accepted %q", cidr)
		}
	}
	if err := domain.ValidateLogicalNetworkCIDR("10.0.0.0/24", nil); err != nil {
		t.Fatal(err)
	}
}
