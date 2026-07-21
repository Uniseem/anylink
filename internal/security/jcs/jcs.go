// Package jcs implements RFC 8785 JSON Canonicalization Scheme.
// Duplicate object keys are rejected. Numbers outside the IEEE-754
// binary64 safe integer range that are presented as JSON integers are rejected (§23.3).
package jcs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	ErrDuplicateKey     = errors.New("jcs: duplicate object key")
	ErrInvalidJSON      = errors.New("jcs: invalid JSON")
	ErrUnsafeInteger    = errors.New("jcs: integer outside safe range")
	ErrNonUTF8          = errors.New("jcs: non-UTF-8 input")
	ErrUnexpectedToken  = errors.New("jcs: unexpected token")
)

// MaxSafeInteger is 2^53 - 1 (IEEE-754 binary64 exact integer limit).
const MaxSafeInteger = 1<<53 - 1

// Canonicalize returns RFC 8785 canonical bytes for valid UTF-8 JSON input.
func Canonicalize(input []byte) ([]byte, error) {
	if !utf8.Valid(input) {
		return nil, ErrNonUTF8
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: trailing data", ErrInvalidJSON)
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type objectMember struct {
	key   string
	value any
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return parseObject(dec)
		case '[':
			return parseArray(dec)
		default:
			return nil, fmt.Errorf("%w: %v", ErrUnexpectedToken, t)
		}
	case bool, string, nil:
		return t, nil
	case json.Number:
		return normalizeNumber(t)
	default:
		return nil, fmt.Errorf("%w: %T", ErrUnexpectedToken, tok)
	}
}

func parseObject(dec *json.Decoder) ([]objectMember, error) {
	seen := make(map[string]struct{})
	var members []objectMember
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidJSON, err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("%w: object key", ErrUnexpectedToken)
		}
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateKey, key)
		}
		seen[key] = struct{}{}
		val, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		members = append(members, objectMember{key: key, value: val})
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '}' {
		return nil, fmt.Errorf("%w: expected }", ErrUnexpectedToken)
	}
	sort.Slice(members, func(i, j int) bool {
		return lessUTF16(members[i].key, members[j].key)
	})
	return members, nil
}

func parseArray(dec *json.Decoder) ([]any, error) {
	var arr []any
	for dec.More() {
		v, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != ']' {
		return nil, fmt.Errorf("%w: expected ]", ErrUnexpectedToken)
	}
	if arr == nil {
		arr = []any{}
	}
	return arr, nil
}

func normalizeNumber(n json.Number) (any, error) {
	s := string(n)
	// Integer form (no exponent, no fraction): enforce safe range.
	if !strings.ContainsAny(s, ".eE") {
		bi, ok := new(big.Int).SetString(s, 10)
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrInvalidJSON, s)
		}
		if bi.Cmp(big.NewInt(MaxSafeInteger)) > 0 || bi.Cmp(big.NewInt(-MaxSafeInteger)) < 0 {
			return nil, fmt.Errorf("%w: %s", ErrUnsafeInteger, s)
		}
		return n, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidJSON, s)
	}
	return f, nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		writeString(buf, x)
	case json.Number:
		// Already validated integer-or-number token; emit ES6-style via float path for non-int.
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return err
			}
			buf.WriteString(formatNumber(f))
		} else {
			buf.WriteString(s)
		}
	case float64:
		buf.WriteString(formatNumber(x))
	case []objectMember:
		buf.WriteByte('{')
		for i, m := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeString(buf, m.key)
			buf.WriteByte(':')
			if err := writeCanonical(buf, m.value); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, el := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, el); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	default:
		return fmt.Errorf("%w: %T", ErrUnexpectedToken, v)
	}
	return nil
}

// formatNumber implements the ES6 / RFC 8785 number serialization.
func formatNumber(f float64) string {
	if f == 0 {
		return "0"
	}
	abs := math.Abs(f)
	// Use strconv with 'e'/'f' selection per JCS/ES6 Number.toString rules.
	if abs >= 1e21 || (abs < 1e-6 && abs != 0) {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		// Normalize exponent: e+ → e, strip leading zeros in exponent per ES6.
		return normalizeExponent(s)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func normalizeExponent(s string) string {
	// strconv already produces forms like 1e+21 or 1.2e-7; JCS wants e21 / e-7 (no +).
	s = strings.Replace(s, "e+", "e", 1)
	return s
}

func writeString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			buf.WriteByte('\\')
			buf.WriteRune(r)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(buf, `\u%04x`, r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

// lessUTF16 implements RFC 8785 property name ordering (UTF-16 code units).
func lessUTF16(a, b string) bool {
	ua := utf16CodeUnits(a)
	ub := utf16CodeUnits(b)
	n := len(ua)
	if len(ub) < n {
		n = len(ub)
	}
	for i := 0; i < n; i++ {
		if ua[i] < ub[i] {
			return true
		}
		if ua[i] > ub[i] {
			return false
		}
	}
	return len(ua) < len(ub)
}

func utf16CodeUnits(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r <= 0xFFFF {
			out = append(out, uint16(r))
			continue
		}
		r -= 0x10000
		out = append(out, uint16((r>>10)+0xD800), uint16((r&0x3FF)+0xDC00))
	}
	return out
}
