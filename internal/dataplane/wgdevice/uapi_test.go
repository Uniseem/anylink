package wgdevice_test

import (
	"strings"
	"testing"

	"anylink/internal/dataplane/wgdevice"
)

func TestBuildAndParseUAPI(t *testing.T) {
	spec := wgdevice.DeviceSpec{
		PrivateKey: strings.Repeat("ab", 32),
		ListenPort: 51820,
		Peers: []wgdevice.PeerSpec{
			{
				PublicKey:               strings.Repeat("cd", 32),
				AllowedIP:               "198.19.0.2/32",
				Endpoint:                "203.0.113.1:51820",
				PersistentKeepaliveSecs: 25,
			},
			{
				PublicKey:               strings.Repeat("ef", 32),
				AllowedIP:               "198.19.0.3/32",
				PersistentKeepaliveSecs: 0,
			},
		},
	}
	uapi := wgdevice.BuildUAPI(spec)
	if !strings.Contains(uapi, "allowed_ip=198.19.0.2/32") {
		t.Fatal(uapi)
	}
	if !strings.Contains(uapi, "replace_peers=true") {
		t.Fatal(uapi)
	}
	if !strings.Contains(uapi, "persistent_keepalive_interval=0") {
		t.Fatal(uapi)
	}

	// Simulate IpcGet with shuffled peer field order.
	get := "private_key=" + strings.Repeat("ab", 32) + "\n" +
		"listen_port=51820\n" +
		"public_key=" + strings.Repeat("cd", 32) + "\n" +
		"endpoint=203.0.113.1:51820\n" +
		"allowed_ip=198.19.0.2/32\n" +
		"persistent_keepalive_interval=25\n" +
		"public_key=" + strings.Repeat("ef", 32) + "\n" +
		"persistent_keepalive_interval=0\n" +
		"allowed_ip=198.19.0.3/32\n"
	view := wgdevice.ParseUAPIGet(get)
	if err := wgdevice.VerifyPeers(spec, view); err != nil {
		t.Fatal(err)
	}
	rm := wgdevice.BuildRemovePeerUAPI(strings.Repeat("cd", 32))
	if !strings.Contains(rm, "remove=true") {
		t.Fatal(rm)
	}
	up := wgdevice.BuildUpsertPeerUAPI(wgdevice.PeerSpec{
		PublicKey: strings.Repeat("11", 32), AllowedIP: "198.19.0.9/32",
	})
	if strings.Contains(up, "replace_peers") || !strings.Contains(up, "allowed_ip=198.19.0.9/32") {
		t.Fatal(up)
	}
}
