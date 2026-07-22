package domain

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/apperror"
)

// Endpoint is a link-scoped UDP reachability target (§1.2 / §4 invariant 9).
// Only the initiator peer stores this; it is not a node-global attribute.
type Endpoint struct {
	Host string `json:"host"` // IP or DNS name
	Port uint16 `json:"port"`
}

func (e Endpoint) String() string {
	if e.Host == "" {
		return ""
	}
	return net.JoinHostPort(e.Host, strconv.Itoa(int(e.Port)))
}

// ValidateEndpoint checks host/port for physical link creation (§8).
func ValidateEndpoint(e Endpoint) error {
	host := strings.TrimSpace(e.Host)
	if host == "" {
		return codedError{Code: apperror.InvalidEndpoint, Msg: "endpoint host required"}
	}
	if e.Port == 0 {
		return codedError{Code: apperror.InvalidPort, Msg: "endpoint port out of range"}
	}
	// Accept literal IP or DNS-like host; reject whitespace/slashes.
	if strings.ContainsAny(host, " \t/\\") {
		return codedError{Code: apperror.InvalidEndpoint, Msg: "invalid endpoint host"}
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsUnspecified() {
			return codedError{Code: apperror.InvalidEndpoint, Msg: "unspecified endpoint host"}
		}
		return nil
	}
	if !validDNSHost(host) {
		return codedError{Code: apperror.InvalidEndpoint, Msg: "invalid endpoint host"}
	}
	return nil
}

func validDNSHost(host string) bool {
	if len(host) == 0 || len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

type codedError struct {
	Code string
	Msg  string
}

func (e codedError) Error() string {
	if e.Msg == "" {
		return e.Code
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Msg)
}

func (e codedError) ErrCode() string { return e.Code }
