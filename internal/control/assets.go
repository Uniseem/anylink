package control

import (
	"io"
	"os"
	"path/filepath"
)

// copyBuiltAssets copies real binaries from search paths into dataDir/assets when present.
func copyBuiltAssets(dataDir string) {
	names := []struct {
		asset string
		bins  []string
	}{
		{"wiremesh-bootstrap-linux-amd64", []string{"wiremesh-bootstrap", "bin/wiremesh-bootstrap", "../bin/wiremesh-bootstrap"}},
		{"wiremesh-bootstrap-linux-arm64", []string{"wiremesh-bootstrap", "bin/wiremesh-bootstrap"}},
		{"wiremesh-agent-linux-amd64", []string{"wiremesh-agent", "bin/wiremesh-agent", "../bin/wiremesh-agent"}},
		{"wiremesh-agent-linux-arm64", []string{"wiremesh-agent", "bin/wiremesh-agent"}},
	}
	for _, item := range names {
		dest := filepath.Join(dataDir, "assets", item.asset)
		for _, src := range item.bins {
			if copyFileIfExists(src, dest) {
				break
			}
		}
	}
}

func copyFileIfExists(src, dest string) bool {
	in, err := os.Open(src)
	if err != nil {
		return false
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return false
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return false
	}
	defer func() { _ = out.Close() }()
	_, err = io.Copy(out, in)
	return err == nil
}
