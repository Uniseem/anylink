// Package harden holds T16 capacity red-lines, overspec stress, and DoD audit hooks (§24 / 附录 C).
package harden

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"sort"
	"time"

	"anylink/internal/controller/compiler"
	"anylink/internal/route/model"
	"anylink/internal/route/simulator"
)

const (
	// SupportedMaxNodes is the v1 support ceiling (§24 / 附录 C).
	SupportedMaxNodes = 200
	// OverspecNodes is stress-only; must not crash and must emit a warning (§24.3).
	OverspecNodes = 300

	// Size red-lines from §24.2.
	MaxSemanticsJSON = 384 * 1024
	MaxNodeConfig    = 512 * 1024
	MaxPrepareEnv    = 768 * 1024
	MaxControlFrame  = 1 * 1024 * 1024

	CompileDeadline200 = 120 * time.Second
	CompileDeadline300 = 120 * time.Second
)

// Metrics captures one compile scale run.
type Metrics struct {
	Nodes            int
	Duration         time.Duration
	MaxSemanticsJSON int
	AllPairsOK       bool
	OverspecWarning  string
}

// BalancedTreeCandidate builds a binary heap-style control tree of n nodes (id 1 = controller).
func BalancedTreeCandidate(n int) compiler.Candidate {
	if n < 1 {
		n = 1
	}
	overlay := netip.MustParsePrefix("198.18.0.0/16")
	transport := netip.MustParsePrefix("198.19.0.0/16")
	nodes := make([]compiler.Node, 0, n)
	links := make([]compiler.Link, 0, n-1)
	for i := 1; i <= n; i++ {
		ob := byte((i >> 8) & 0xff)
		oc := byte(i & 0xff)
		nodes = append(nodes, compiler.Node{
			ID:        model.NodeID(i),
			Overlay:   netip.AddrFrom4([4]byte{198, 18, ob, oc}),
			Transport: netip.AddrFrom4([4]byte{198, 19, ob, oc}),
		})
	}
	for i := 2; i <= n; i++ {
		parent := i / 2
		linkID := model.LinkID(10000 + i)
		nodes[i-1].ControlParent = model.NodeID(parent)
		nodes[i-1].ControlLink = linkID
		links = append(links, compiler.Link{
			ID: linkID, ListenerNodeID: model.NodeID(parent), InitiatorNodeID: model.NodeID(i), Kind: "control",
		})
	}
	return compiler.Candidate{
		OverlayCIDR: overlay, TransportCIDR: transport, OverlayMTU: 1280,
		ControllerID: 1, Nodes: nodes, Links: links,
	}
}

// SemanticsJSONSize returns canonical JSON size for one node's semantics (§24.2).
func SemanticsJSONSize(sem *compiler.NodeSemantics) (int, error) {
	if sem == nil {
		return 0, fmt.Errorf("harden: nil semantics")
	}
	b, err := json.Marshal(sem)
	if err != nil {
		return 0, err
	}
	return len(b), nil
}

// CompileScale compiles a balanced tree and checks red-lines.
// For n > SupportedMaxNodes, OverspecWarning is set and all-pairs is sampled
// (full O(N²) is the 200-node support gate only).
func CompileScale(n int, deadline time.Duration) (Metrics, error) {
	m := Metrics{Nodes: n}
	if n > SupportedMaxNodes {
		m.OverspecWarning = fmt.Sprintf("overspec: %d nodes exceeds v1 support ceiling %d", n, SupportedMaxNodes)
	}
	cand := BalancedTreeCandidate(n)
	done := make(chan struct {
		maxSz int
		ok    bool
		err   error
	}, 1)
	start := time.Now()
	go func() {
		ex, err := compiler.ExpandPolicies(cand)
		if err != nil {
			done <- struct {
				maxSz int
				ok    bool
				err   error
			}{0, false, err}
			return
		}
		sem, view, err := compiler.CompileAllNodeSemantics(cand, ex)
		if err != nil {
			done <- struct {
				maxSz int
				ok    bool
				err   error
			}{0, false, err}
			return
		}
		maxSz := 0
		for _, s := range sem {
			sz, err := SemanticsJSONSize(s)
			if err != nil {
				done <- struct {
					maxSz int
					ok    bool
					err   error
				}{0, false, err}
				return
			}
			if sz > maxSz {
				maxSz = sz
			}
		}
		if n <= SupportedMaxNodes {
			if err := compiler.ValidateAllPairs(view); err != nil {
				done <- struct {
					maxSz int
					ok    bool
					err   error
				}{maxSz, false, err}
				return
			}
			if maxSz > MaxSemanticsJSON {
				done <- struct {
					maxSz int
					ok    bool
					err   error
				}{maxSz, false, fmt.Errorf("harden: semantics JSON %d exceeds %d", maxSz, MaxSemanticsJSON)}
				return
			}
			done <- struct {
				maxSz int
				ok    bool
				err   error
			}{maxSz, true, nil}
			return
		}
		// Overspec: O(N) sample (to/from controller) — must not crash; warn only.
		ok := sampleControllerPairs(view)
		done <- struct {
			maxSz int
			ok    bool
			err   error
		}{maxSz, ok, nil}
	}()
	select {
	case <-time.After(deadline):
		return m, fmt.Errorf("harden: compile deadline exceeded for %d nodes", n)
	case r := <-done:
		m.Duration = time.Since(start)
		m.MaxSemanticsJSON = r.maxSz
		m.AllPairsOK = r.ok
		if r.err != nil {
			return m, r.err
		}
		return m, nil
	}
}

func sampleControllerPairs(view *model.SnapshotRuntime) bool {
	var ids []model.NodeID
	for id := range view.Nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) == 0 {
		return false
	}
	root := ids[0]
	for _, id := range ids {
		if id == root {
			continue
		}
		if tr := simulator.SimulateFlow(view, id, root); tr.Result != simulator.FlowDelivered {
			return false
		}
		if tr := simulator.SimulateFlow(view, root, id); tr.Result != simulator.FlowDelivered {
			return false
		}
	}
	return true
}

// AppendixCChecklist lists DoD items and whether automated coverage exists in-repo (T16 audit).
type ChecklistItem struct {
	ID      string
	Title   string
	Covered bool
	Note    string
}

func AppendixCChecklist() []ChecklistItem {
	return []ChecklistItem{
		{ID: "C200", Title: "200-node compile + size red-line", Covered: true, Note: "internal/harden"},
		{ID: "C300", Title: "300-node overspec stress (warn, no crash)", Covered: true, Note: "internal/harden"},
		{ID: "Csec", Title: "secret redaction", Covered: true, Note: "internal/uiapi"},
		{ID: "Cupd", Title: "update binary+DB coupled rollback", Covered: true, Note: "internal/update"},
		{ID: "Cdel", Title: "delete transit keeps forwarding until detach", Covered: true, Note: "internal/delete"},
		{ID: "Csbom", Title: "SBOM + cross-build", Covered: true, Note: "Makefile / CI"},
		{ID: "Cfuzz", Title: "packet fuzz", Covered: true, Note: "internal/dataplane/packet"},
		{ID: "Cschema", Title: "OpenAPI/JSON schema/SQL contracts", Covered: true, Note: "spec/"},
		{ID: "Cnetns", Title: "M0 five-node Linux netns", Covered: false, Note: "requires Linux netns harness beyond CI unit gates"},
		{ID: "Ccrash", Title: "full controller crash matrix at every epoch phase", Covered: false, Note: "partial via epoch/journal tests; full matrix is ops soak"},
	}
}
