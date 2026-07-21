package control

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"anylink/internal/controller/provisioning"
	"anylink/internal/mgmt/bootstrap"
)

func (j *JoinService) Mount(mux *http.ServeMux) {
	if j == nil {
		return
	}
	mux.HandleFunc("GET /bootstrap/sha256/{digest}", j.handleBootstrapGet)
	mux.HandleFunc("POST /join/claim", j.handleClaim)
	mux.HandleFunc("POST /join/prepared", j.handlePrepared)
	mux.HandleFunc("POST /join/ready", j.handleReady)
	mux.HandleFunc("GET /join/ready/{jti}", j.handleGetReady)
}

func (j *JoinService) handleBootstrapGet(w http.ResponseWriter, r *http.Request) {
	dig := strings.ToLower(r.PathValue("digest"))
	b, err := j.Bootstrap.AnonymousGet(dig)
	if err != nil {
		if err == bootstrap.ErrUnauthorized {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"sha256:`+dig+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

func (j *JoinService) handleClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JTI            string `json:"jti"`
		Nonce          string `json:"nonce"`
		KeyFingerprint string `json:"key_fingerprint"`
		NodeName       string `json:"node_name"`
		CSRPEM         string `json:"csr_pem"`
		WGPublicHex    string `json:"wg_public_key"`
		SignPublicHex  string `json:"sign_public_key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	sess, err := j.Ctl.Claim(provisioning.ClaimRequest{
		JTI: req.JTI, Nonce: req.Nonce, KeyFingerprint: req.KeyFingerprint, Now: time.Now().Unix(),
	})
	if err != nil {
		status := http.StatusBadRequest
		if err == provisioning.ErrTicketExpired || err == provisioning.ErrTicketReplay {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	j.lockExtras()
	if _, ok := j.extras[req.JTI]; !ok {
		j.extras[req.JTI] = &claimExtras{
			NodeName: req.NodeName, CSRPPEM: req.CSRPEM,
			WGPublicHex: req.WGPublicHex, SignPublicHex: req.SignPublicHex,
		}
	}
	j.unlockExtras()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sess)
}

func (j *JoinService) handlePrepared(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JTI string `json:"jti"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := j.Ctl.MarkListenerPrepared(req.JTI); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (j *JoinService) handleReady(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JTI string `json:"jti"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	// Control-hosted listener: MarkListenerPrepared + Ready, then install WG peer if claim carried pubkey.
	_ = j.Ctl.MarkListenerPrepared(req.JTI)
	if err := j.Ctl.Ready(req.JTI); err != nil {
		status := http.StatusBadRequest
		if err == provisioning.ErrReadyBeforePrep {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	payload, err := j.readyPayloadFor(req.JTI)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	j.lockExtras()
	ex := j.extras[req.JTI]
	j.unlockExtras()
	if ex != nil && j.DP != nil && ex.WGPublicHex != "" && ex.TransportIP != "" {
		if err := j.DP.InstallListenerPeer(ex.WGPublicHex, ex.TransportIP); err != nil {
			http.Error(w, "peer install: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func (j *JoinService) handleGetReady(w http.ResponseWriter, r *http.Request) {
	jti := r.PathValue("jti")
	payload, err := j.readyPayloadFor(jti)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func (j *JoinService) readyPayloadFor(jti string) (map[string]any, error) {
	// Session must already be ready (POST /join/ready) before GET returns payload.
	j.lockExtras()
	defer j.unlockExtras()
	ex := j.extras[jti]
	if ex == nil {
		ex = &claimExtras{}
		j.extras[jti] = ex
	}
	if ex.ReadyPayload != nil {
		return ex.ReadyPayload, nil
	}
	// Need pending node id from controller — probe via Claim idempotent fields not available.
	// Use Pool-side: scan by requiring Ready state through a small helper.
	sess, err := j.Ctl.Session(jti)
	if err != nil {
		return nil, err
	}
	if sess.State != "ready" {
		return nil, provisioning.ErrReadyBeforePrep
	}
	return j.buildReadyPayload(jti, sess.PendingNodeID, ex)
}
