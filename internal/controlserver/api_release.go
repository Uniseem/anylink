package controlserver

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"github.com/FengYuchen1314/anylink/internal/release"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

var releaseSlotPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func (s *Server) handleGetRelease(w http.ResponseWriter, r *http.Request) {
	slot := r.PathValue("slot")
	if slot == "" {
		slot = "stable"
	}
	if !releaseSlotPattern.MatchString(slot) {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(s.cfg.DataDir, "assets", "releases", slot+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (s *Server) handleGetAgentAsset(w http.ResponseWriter, r *http.Request) {
	arch := r.PathValue("arch")
	if !validReleaseArch(arch) {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(s.cfg.DataDir, "assets", "wiremesh-agent-"+arch)
	b, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(b)
}

func (s *Server) handlePublishRelease(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var body json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	slot := r.PathValue("slot")
	if slot == "" {
		slot = "stable"
	}
	if !releaseSlotPattern.MatchString(slot) {
		http.Error(w, "invalid release slot", http.StatusBadRequest)
		return
	}
	var manifest release.Manifest
	if err := json.Unmarshal(body, &manifest); err != nil || manifest.Slot != slot {
		http.Error(w, "invalid release manifest", http.StatusBadRequest)
		return
	}
	pub, err := sign.LoadPublic(filepath.Join(s.cfg.DataDir, "identity", "command_sign.pub"))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		http.Error(w, "command signing public key unavailable", http.StatusInternalServerError)
		return
	}
	if err := release.VerifyManifest(manifest, pub); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	dir := filepath.Join(s.cfg.DataDir, "assets", "releases")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	tmp := filepath.Join(dir, slot+".json.tmp")
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := os.Rename(tmp, filepath.Join(dir, slot+".json")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
