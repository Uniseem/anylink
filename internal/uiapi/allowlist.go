package uiapi

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// AccessConfig controls UI source allowlisting (§18.1).
type AccessConfig struct {
	// AllowCIDRs are permitted client sources (default: loopback only when empty).
	AllowCIDRs []netip.Prefix
	// TrustedProxies may set X-Forwarded-For / Forwarded; others are ignored.
	TrustedProxies []netip.Prefix
}

func DefaultAccessConfig() AccessConfig {
	return AccessConfig{
		AllowCIDRs: []netip.Prefix{
			netip.MustParsePrefix("127.0.0.1/32"),
			netip.MustParsePrefix("::1/128"),
		},
	}
}

func (c AccessConfig) allowContains(ip netip.Addr) bool {
	cidrs := c.AllowCIDRs
	if len(cidrs) == 0 {
		cidrs = DefaultAccessConfig().AllowCIDRs
	}
	for _, p := range cidrs {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func (c AccessConfig) proxyTrusted(ip netip.Addr) bool {
	for _, p := range c.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP resolves the client address per §18.1:
// default TCP RemoteAddr; proxy headers only when RemoteAddr is a trusted proxy;
// use the rightmost (closest to server) untrusted hop in the forwarded chain.
func (c AccessConfig) ClientIP(r *http.Request) (netip.Addr, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remote, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, err
	}
	if !c.proxyTrusted(remote) {
		return remote, nil
	}
	chain := forwardedChain(r)
	if len(chain) == 0 {
		return remote, nil
	}
	// Closest-to-server algorithm: walk from the right; first address not in
	// TrustedProxies is the client. If all are trusted, use the leftmost.
	for i := len(chain) - 1; i >= 0; i-- {
		if !c.proxyTrusted(chain[i]) {
			return chain[i], nil
		}
	}
	return chain[0], nil
}

func forwardedChain(r *http.Request) []netip.Addr {
	var out []netip.Addr
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		for _, part := range strings.Split(xff, ",") {
			part = strings.TrimSpace(part)
			if a, err := netip.ParseAddr(part); err == nil {
				out = append(out, a)
			}
		}
		return out
	}
	if fwd := r.Header.Get("Forwarded"); fwd != "" {
		// Minimal parse: for=ip in comma-separated elements.
		for _, el := range strings.Split(fwd, ",") {
			el = strings.TrimSpace(el)
			for _, kv := range strings.Split(el, ";") {
				kv = strings.TrimSpace(kv)
				if !strings.HasPrefix(strings.ToLower(kv), "for=") {
					continue
				}
				v := strings.TrimPrefix(kv[4:], `"`)
				v = strings.TrimSuffix(v, `"`)
				v = strings.Trim(v, "[]")
				if host, _, err := net.SplitHostPort(v); err == nil {
					v = host
				}
				if a, err := netip.ParseAddr(v); err == nil {
					out = append(out, a)
				}
			}
		}
	}
	return out
}

// AllowlistMiddleware rejects UI requests whose resolved client IP is not allowlisted.
func AllowlistMiddleware(cfg AccessConfig, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, err := cfg.ClientIP(r)
		if err != nil || !cfg.allowContains(ip) {
			writeError(w, http.StatusForbidden, "forbidden_source", "client source not allowlisted", nil, newRequestID())
			return
		}
		next.ServeHTTP(w, r)
	})
}
