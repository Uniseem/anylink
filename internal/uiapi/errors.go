package uiapi

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
)

// APIError is the unified UI error model (§18.6 / OpenAPI Error).
type APIError struct {
	Error     string         `json:"error"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details"`
	RequestID string         `json:"request_id"`
}

func newRequestID() string {
	return uuid.NewString()
}

func writeError(w http.ResponseWriter, status int, code, message string, details map[string]any, requestID string) {
	if requestID == "" {
		requestID = newRequestID()
	}
	if details == nil {
		details = map[string]any{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Request-Id", requestID)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(APIError{
		Error:     code,
		Message:   SanitizeErrorMessage(message),
		Details:   RedactJSONMap(details),
		RequestID: requestID,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	_ = enc.Encode(v)
}
