package uiapi

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	reTicket    = regexp.MustCompile(`(?i)(ticket|join[_-]?ticket|install[_-]?command)\s*[:=]\s*\S+`)
	reBearer    = regexp.MustCompile(`(?i)(authorization|session[_-]?token|cookie)\s*[:=]\s*\S+`)
	rePEMKey    = regexp.MustCompile(`-----BEGIN [^-]*PRIVATE KEY-----[\s\S]*?-----END [^-]*PRIVATE KEY-----`)
	reCSRBody   = regexp.MustCompile(`-----BEGIN CERTIFICATE REQUEST-----[\s\S]*?-----END CERTIFICATE REQUEST-----`)
	reHexSecret = regexp.MustCompile(`(?i)\b(private_key|session_id|csrf_secret)=[0-9a-f]{16,}\b`)
)

// RedactSecrets strips Ticket / Session / private key / CSR material from free text (§18.6).
func RedactSecrets(s string) string {
	s = rePEMKey.ReplaceAllString(s, "[REDACTED_PRIVATE_KEY]")
	s = reCSRBody.ReplaceAllString(s, "[REDACTED_CSR]")
	s = reTicket.ReplaceAllString(s, "$1=[REDACTED]")
	s = reBearer.ReplaceAllString(s, "$1=[REDACTED]")
	s = reHexSecret.ReplaceAllString(s, "${1}=[REDACTED]")
	return s
}

// RedactJSONMap removes sensitive keys from a details object before API emission.
func RedactJSONMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		lk := strings.ToLower(k)
		switch {
		case strings.Contains(lk, "ticket"),
			strings.Contains(lk, "session"),
			strings.Contains(lk, "password"),
			strings.Contains(lk, "private"),
			strings.Contains(lk, "csrf"),
			lk == "authorization",
			strings.Contains(lk, "install_command"),
			strings.Contains(lk, "csr"):
			out[k] = "[REDACTED]"
		default:
			switch t := v.(type) {
			case string:
				out[k] = RedactSecrets(t)
			case map[string]any:
				out[k] = RedactJSONMap(t)
			default:
				out[k] = v
			}
		}
	}
	return out
}

// SanitizeErrorMessage applies redaction to an error message string.
func SanitizeErrorMessage(msg string) string {
	return RedactSecrets(msg)
}

// MustRedactedJSON ensures marshaled API payloads do not embed raw secrets.
func MustRedactedJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"error":"internal","message":"marshal failed","details":{},"request_id":"00000000-0000-0000-0000-000000000000"}`)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err == nil {
		b, err = json.Marshal(RedactJSONMap(m))
		if err != nil {
			return []byte(`{}`)
		}
		return b
	}
	return []byte(RedactSecrets(string(b)))
}
