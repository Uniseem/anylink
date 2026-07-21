// Package tlsmux selects ALPN-specific TLS configs on a shared mgmt port (§8.1 / T07).
package tlsmux

import (
	"crypto/tls"
	"errors"
	"fmt"
)

const (
	ALPNCtl     = "anylink-ctl/1"
	ALPNAsset   = "anylink-asset/1"
	ALPNH2      = "h2"
	ALPNHTTP11  = "http/1.1"
)

var ErrNoALPNMatch = errors.New("tlsmux: no matching ALPN")

// Configs holds independent TLS configs per ALPN family.
type Configs struct {
	Ctl   *tls.Config // RequireAndVerifyClientCert, NextProtos=[anylink-ctl/1]
	Asset *tls.Config // RequireAndVerifyClientCert, NextProtos=[anylink-asset/1]
	HTTPS *tls.Config // NoClientCert, NextProtos=[h2, http/1.1]
}

// NewListenerTLS returns a base tls.Config whose GetConfigForClient picks by ALPN offer.
func NewListenerTLS(c Configs) (*tls.Config, error) {
	if c.Ctl == nil || c.Asset == nil || c.HTTPS == nil {
		return nil, errors.New("tlsmux: all configs required")
	}
	ctl := c.Ctl.Clone()
	ctl.MinVersion = tls.VersionTLS13
	ctl.MaxVersion = tls.VersionTLS13
	ctl.ClientAuth = tls.RequireAndVerifyClientCert
	ctl.NextProtos = []string{ALPNCtl}

	asset := c.Asset.Clone()
	asset.MinVersion = tls.VersionTLS13
	asset.MaxVersion = tls.VersionTLS13
	asset.ClientAuth = tls.RequireAndVerifyClientCert
	asset.NextProtos = []string{ALPNAsset}

	https := c.HTTPS.Clone()
	https.MinVersion = tls.VersionTLS13
	https.MaxVersion = tls.VersionTLS13
	https.ClientAuth = tls.NoClientCert
	https.NextProtos = []string{ALPNH2, ALPNHTTP11}

	base := &tls.Config{
		MinVersion: tls.VersionTLS13,
		MaxVersion: tls.VersionTLS13,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			offers := map[string]struct{}{}
			for _, p := range hello.SupportedProtos {
				offers[p] = struct{}{}
			}
			// Priority: ctl > asset > https (§8.1).
			if _, ok := offers[ALPNCtl]; ok {
				return ctl, nil
			}
			if _, ok := offers[ALPNAsset]; ok {
				return asset, nil
			}
			if _, ok := offers[ALPNH2]; ok {
				return https, nil
			}
			if _, ok := offers[ALPNHTTP11]; ok {
				return https, nil
			}
			return nil, fmt.Errorf("%w: %v", ErrNoALPNMatch, hello.SupportedProtos)
		},
	}
	return base, nil
}

// SelectForTest exposes the ALPN decision without a real handshake.
func SelectForTest(c Configs, offered []string) (nextProtos []string, clientAuth tls.ClientAuthType, err error) {
	base, err := NewListenerTLS(c)
	if err != nil {
		return nil, 0, err
	}
	cfg, err := base.GetConfigForClient(&tls.ClientHelloInfo{SupportedProtos: offered})
	if err != nil {
		return nil, 0, err
	}
	return append([]string(nil), cfg.NextProtos...), cfg.ClientAuth, nil
}
