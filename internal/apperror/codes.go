// Package apperror defines WireMesh error codes from baseline §21.
package apperror

const (
	NotImplemented = "ERR_NOT_IMPLEMENTED"

	NodeOffline           = "ERR_NODE_OFFLINE"
	NodeNotFound          = "ERR_NODE_NOT_FOUND"
	DuplicateLink         = "ERR_DUPLICATE_LINK"
	LinkInUse             = "ERR_LINK_IN_USE"
	LinkNotReady          = "ERR_LINK_NOT_READY"
	InvalidEndpoint       = "ERR_INVALID_ENDPOINT"
	InvalidPort           = "ERR_INVALID_PORT"
	RoleImmutable         = "ERR_ROLE_IMMUTABLE"
	NetworkCIDROverlap    = "ERR_NETWORK_CIDR_OVERLAP"
	NetworkNotConnected   = "ERR_NETWORK_NOT_CONNECTED"
	NetworkCycle          = "ERR_NETWORK_CYCLE"
	NetworkTooSmall       = "ERR_NETWORK_TOO_SMALL"
	AddressPoolExhausted  = "ERR_ADDRESS_POOL_EXHAUSTED"
	NodeAlreadyMember     = "ERR_NODE_ALREADY_MEMBER"
	AddLeafOnly           = "ERR_ADD_LEAF_ONLY"
	RemoveLeafOnly        = "ERR_REMOVE_LEAF_ONLY"
	NodeIsTransit         = "ERR_NODE_IS_TRANSIT"
	ConfigConflict        = "ERR_CONFIG_CONFLICT"
	PrepareFailed         = "ERR_PREPARE_FAILED"
	ActivateFailed        = "ERR_ACTIVATE_FAILED"
	RollbackIncomplete    = "ERR_ROLLBACK_INCOMPLETE"
	ControllerUnreachable = "ERR_CONTROLLER_ENDPOINT_UNREACHABLE"
	ControllerNotAcked    = "ERR_CONTROLLER_ENDPOINT_NOT_ACKED"
)

// Known lists every documented v1 error code for contract tests.
var Known = []string{
	NotImplemented,
	NodeOffline,
	NodeNotFound,
	DuplicateLink,
	LinkInUse,
	LinkNotReady,
	InvalidEndpoint,
	InvalidPort,
	RoleImmutable,
	NetworkCIDROverlap,
	NetworkNotConnected,
	NetworkCycle,
	NetworkTooSmall,
	AddressPoolExhausted,
	NodeAlreadyMember,
	AddLeafOnly,
	RemoveLeafOnly,
	NodeIsTransit,
	ConfigConflict,
	PrepareFailed,
	ActivateFailed,
	RollbackIncomplete,
	ControllerUnreachable,
	ControllerNotAcked,
}
