package domain

// Hop is one simulated forwarding step (§10.4).
type Hop struct {
	NodeID     string `json:"node_id"`
	NextNodeID string `json:"next_node_id"`
	LinkID     string `json:"link_id"`
}

// FlowTrace is the result of all-pairs path simulation (§10.4).
type FlowTrace struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Hops        []Hop  `json:"hops"`
	Delivered   bool   `json:"delivered"`
	Loop        bool   `json:"loop"`
	DropReason  string `json:"drop_reason,omitempty"`
}
