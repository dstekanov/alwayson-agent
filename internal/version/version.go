// Package version is the build identity returned by the MCP get_version tool.
package version

import "runtime"

// Version, Commit, and BuildDate can be set with -ldflags at build time.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildDate = "unknown"
)

// Info is the get_version payload. It carries build identity only.
// The Kubernetes context and API server address are intentionally absent.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	GoVersion string `json:"goVersion"`
}

// Current returns the build identity for this process.
func Current() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
	}
}
