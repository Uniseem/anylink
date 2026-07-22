// Package buildinfo exposes WireMesh binary metadata (T00).
package buildinfo

import (
	"fmt"
	"io"
	"strings"
)

// Injected at link time via -ldflags.
var (
	Version       = "0.0.0-dev"
	Commit        = "unknown"
	BuildTime     = "unknown"
	SchemaVersion = "1"
)

// Info holds parsed build metadata.
type Info struct {
	Binary        string
	Version       string
	Commit        string
	BuildTime     string
	SchemaVersion string
}

func Get(binary string) Info {
	return Info{
		Binary:        binary,
		Version:       Version,
		Commit:        Commit,
		BuildTime:     BuildTime,
		SchemaVersion: SchemaVersion,
	}
}

// WriteVersion prints a stable, grep-friendly version line for CI and operators.
func WriteVersion(w io.Writer, binary string) error {
	i := Get(binary)
	_, err := fmt.Fprintf(w, "%s %s commit=%s built=%s schema=%s\n",
		i.Binary, i.Version, i.Commit, i.BuildTime, i.SchemaVersion)
	return err
}

// IsDev reports whether this is a non-release build.
func IsDev() bool {
	return strings.HasSuffix(Version, "-dev") || Version == "0.0.0-dev"
}
