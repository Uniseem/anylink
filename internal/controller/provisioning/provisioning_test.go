package provisioning_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"anylink/internal/controller/provisioning"
)

func TestTicketClaimIdempotentAndReplay(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ticket := &provisioning.Ticket{
		NetworkID:  "11111111-1111-1111-1111-111111111111",
		JTI:        "22222222-2222-2222-2222-222222222222",
		ListenerID: 1, ListenerEndpointHost: "203.0.113.1",
		WGEndpointPort: 51820, MgmtEndpointPort: 443,
		IssuedAt: time.Now().Unix(), ClaimBefore: time.Now().Add(15 * time.Minute).Unix(),
		RequestedRelease: "1.0.0",
	}
	if err := provisioning.SignTicket(priv, ticket); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ticket)
	if _, err := provisioning.VerifyTicket(priv.Public().(ed25519.PublicKey), raw); err != nil {
		t.Fatal(err)
	}

	ctl := provisioning.NewController(priv.Public().(ed25519.PublicKey))
	ctl.RegisterTicket(ticket)
	s1, err := ctl.Claim(provisioning.ClaimRequest{JTI: ticket.JTI, Nonce: "n1", KeyFingerprint: "fp1", Now: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := ctl.Claim(provisioning.ClaimRequest{JTI: ticket.JTI, Nonce: "n1", KeyFingerprint: "fp1", Now: time.Now().Unix()})
	if err != nil || s2.PendingNodeID != s1.PendingNodeID {
		t.Fatal(err)
	}
	if _, err := ctl.Claim(provisioning.ClaimRequest{JTI: ticket.JTI, Nonce: "n2", KeyFingerprint: "fpX", Now: time.Now().Unix()}); !errors.Is(err, provisioning.ErrTicketReplay) {
		t.Fatalf("%v", err)
	}
}

func TestClaimBeforeControllerClock(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	ticket := &provisioning.Ticket{
		NetworkID: "11111111-1111-1111-1111-111111111111", JTI: "33333333-3333-3333-3333-333333333333",
		ListenerID: 1, ListenerEndpointHost: "127.0.0.1", WGEndpointPort: 1, MgmtEndpointPort: 1,
		IssuedAt: 1, ClaimBefore: 100, RequestedRelease: "1.0.0",
	}
	_ = provisioning.SignTicket(priv, ticket)
	ctl := provisioning.NewController(priv.Public().(ed25519.PublicKey))
	ctl.RegisterTicket(ticket)
	if _, err := ctl.Claim(provisioning.ClaimRequest{JTI: ticket.JTI, Nonce: "n", KeyFingerprint: "f", Now: 101}); !errors.Is(err, provisioning.ErrTicketExpired) {
		t.Fatal(err)
	}
}

func TestPreparedBeforeReady(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	ticket := &provisioning.Ticket{
		NetworkID: "11111111-1111-1111-1111-111111111111", JTI: "44444444-4444-4444-4444-444444444444",
		ListenerID: 1, ListenerEndpointHost: "127.0.0.1", WGEndpointPort: 1, MgmtEndpointPort: 1,
		IssuedAt: 1, ClaimBefore: 0, RequestedRelease: "1.0.0",
	}
	_ = provisioning.SignTicket(priv, ticket)
	ctl := provisioning.NewController(priv.Public().(ed25519.PublicKey))
	ctl.RegisterTicket(ticket)
	_, _ = ctl.Claim(provisioning.ClaimRequest{JTI: ticket.JTI, Nonce: "n", KeyFingerprint: "f", Now: 1})
	if err := ctl.Ready(ticket.JTI); !errors.Is(err, provisioning.ErrReadyBeforePrep) {
		t.Fatal(err)
	}
	_ = ctl.MarkListenerPrepared(ticket.JTI)
	if err := ctl.Ready(ticket.JTI); err != nil {
		t.Fatal(err)
	}
}

func TestAddressBurnNoReuse(t *testing.T) {
	p := provisioning.NewAddressPool()
	if err := p.Allocate(1, "198.18.0.2", "198.19.0.2"); err != nil {
		t.Fatal(err)
	}
	p.BurnNode("198.18.0.2", "198.19.0.2")
	if err := p.Allocate(2, "198.18.0.2", "198.19.0.9"); !errors.Is(err, provisioning.ErrAddressReuse) {
		t.Fatal(err)
	}
}
