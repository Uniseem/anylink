package controlserver

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
)

// ProbeControllerEndpoint performs HTTPS reachability check (T13 probe).
func ProbeControllerEndpoint(ctx context.Context, baseURL string, caPEM []byte, networkID string) error {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("controlserver: bad ca pem")
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs: pool, MinVersion: tls.VersionTLS13,
				VerifyConnection: func(cs tls.ConnectionState) error {
					if len(cs.PeerCertificates) == 0 {
						return fmt.Errorf("controlserver: endpoint certificate missing")
					}
					return pki.VerifyControllerURI(cs.PeerCertificates[0], networkID)
				},
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %v", apperror.ControllerUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: http %d", apperror.ControllerUnreachable, resp.StatusCode)
	}
	var health struct {
		OK        bool   `json:"ok"`
		NetworkID string `json:"network_id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&health); err != nil || !health.OK || health.NetworkID != networkID {
		return fmt.Errorf("%s: controller identity mismatch", apperror.ControllerUnreachable)
	}
	return nil
}
