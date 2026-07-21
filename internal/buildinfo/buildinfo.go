// Package buildinfo exposes compile-time version metadata for Anylink binaries.
// Values are injected via -ldflags; defaults are for local `go run` / `go test`.
package buildinfo

import (
	"fmt"
	"io"
	"runtime"
)

// Injected by ldflags at release build time.
var (
	Version   = "0.0.0-dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

// Protocol and schema ranges are frozen for v1 (§38).
const (
	ProtocolMin = 1
	ProtocolMax = 1

	ConfigSchemaMin = 1
	ConfigSchemaMax = 1

	LocalStateSchemaMin = 1
	LocalStateSchemaMax = 1

	ControllerDBSchemaFrom = 1
	ControllerDBSchemaTo   = 1
)

// Info is a path-safe snapshot of build metadata (no filesystem paths, no usernames).
type Info struct {
	Binary                 string `json:"binary"`
	Version                string `json:"version"`
	Commit                 string `json:"commit"`
	BuildTime              string `json:"build_time"`
	GoVersion              string `json:"go_version"`
	Platform               string `json:"platform"`
	ProtocolMin            int    `json:"protocol_min"`
	ProtocolMax            int    `json:"protocol_max"`
	ConfigSchemaMin        int    `json:"config_schema_min"`
	ConfigSchemaMax        int    `json:"config_schema_max"`
	LocalStateSchemaMin    int    `json:"local_state_schema_min"`
	LocalStateSchemaMax    int    `json:"local_state_schema_max"`
	ControllerDBSchemaFrom int    `json:"controller_db_schema_from"`
	ControllerDBSchemaTo   int    `json:"controller_db_schema_to"`
}

// Current returns metadata for the named binary.
func Current(binary string) Info {
	return Info{
		Binary:                 binary,
		Version:                Version,
		Commit:                 Commit,
		BuildTime:              BuildTime,
		GoVersion:              runtime.Version(),
		Platform:               runtime.GOOS + "/" + runtime.GOARCH,
		ProtocolMin:            ProtocolMin,
		ProtocolMax:            ProtocolMax,
		ConfigSchemaMin:        ConfigSchemaMin,
		ConfigSchemaMax:        ConfigSchemaMax,
		LocalStateSchemaMin:    LocalStateSchemaMin,
		LocalStateSchemaMax:    LocalStateSchemaMax,
		ControllerDBSchemaFrom: ControllerDBSchemaFrom,
		ControllerDBSchemaTo:   ControllerDBSchemaTo,
	}
}

// WriteVersion writes the §30.3 --version text format to w.
func WriteVersion(w io.Writer, binary string) error {
	i := Current(binary)
	_, err := fmt.Fprintf(w,
		"%s version %s\n"+
			"commit: %s\n"+
			"build_time: %s\n"+
			"go: %s\n"+
			"platform: %s\n"+
			"protocol: %d-%d\n"+
			"config_schema: %d-%d\n"+
			"local_state_schema: %d-%d\n"+
			"controller_db_schema: %d-%d\n",
		i.Binary, i.Version,
		i.Commit,
		i.BuildTime,
		i.GoVersion,
		i.Platform,
		i.ProtocolMin, i.ProtocolMax,
		i.ConfigSchemaMin, i.ConfigSchemaMax,
		i.LocalStateSchemaMin, i.LocalStateSchemaMax,
		i.ControllerDBSchemaFrom, i.ControllerDBSchemaTo,
	)
	return err
}
