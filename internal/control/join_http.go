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
	if err := j.Ctl.Ready(req.JTI); err != nil {
		status := http.StatusBadRequest
		if err == provisioning.ErrReadyBeforePrep {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"state": "ready", "jti": req.JTI})
}
