package tlsmux_test

import (
	"crypto/tls"
	"errors"
	"testing"

	"anylink/internal/mgmt/tlsmux"
)

func TestALPNSelection(t *testing.T) {
	c := tlsmux.Configs{
		Ctl:   &tls.Config{},
		Asset: &tls.Config{},
		HTTPS: &tls.Config{},
	}
	protos, auth, err := tlsmux.SelectForTest(c, []string{tlsmux.ALPNCtl, tlsmux.ALPNH2})
	if err != nil || auth != tls.RequireAndVerifyClientCert || len(protos) != 1 || protos[0] != tlsmux.ALPNCtl {
		t.Fatalf("%v %v %v", protos, auth, err)
	}
	protos, auth, err = tlsmux.SelectForTest(c, []string{tlsmux.ALPNH2})
	if err != nil || auth != tls.NoClientCert {
		t.Fatal(err)
	}
	if _, _, err := tlsmux.SelectForTest(c, []string{"http/1.0"}); !errors.Is(err, tlsmux.ErrNoALPNMatch) {
		t.Fatalf("%v", err)
	}
}

func TestNoProtocolDowngradeOnCtlOffer(t *testing.T) {
	c := tlsmux.Configs{Ctl: &tls.Config{}, Asset: &tls.Config{}, HTTPS: &tls.Config{}}
	// Offering ctl+h2 must never select the browser config (no client cert).
	_, auth, err := tlsmux.SelectForTest(c, []string{tlsmux.ALPNH2, tlsmux.ALPNCtl})
	if err != nil || auth != tls.RequireAndVerifyClientCert {
		t.Fatalf("downgrade risk: %v %v", auth, err)
	}
}
