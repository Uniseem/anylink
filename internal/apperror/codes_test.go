package apperror_test

import (
	"strings"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/apperror"
)

func TestCodesAreERRPrefixed(t *testing.T) {
	for _, c := range apperror.Known {
		if !strings.HasPrefix(c, "ERR_") {
			t.Fatalf("bad code: %s", c)
		}
	}
}

func TestNotImplementedMatchesBaseline(t *testing.T) {
	if apperror.NotImplemented != "ERR_NOT_IMPLEMENTED" {
		t.Fatal(apperror.NotImplemented)
	}
}
