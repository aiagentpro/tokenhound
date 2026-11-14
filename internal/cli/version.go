package cli

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// versionInfo is the JSON shape of `tokenhound version --format json`.
type versionInfo struct {
	Version               string `json:"version"`
	Commit                string `json:"commit"`
	Date                  string `json:"date"`
	RegistrySnapshot      string `json:"registry_snapshot"`
	RegistrySchemaVersion int    `json:"registry_schema_version"`
	GoVersion             string `json:"go_version"`
	OS                    string `json:"os"`
	Arch                  string `json:"arch"`
}

func (a *app) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "version",
		Short:       "Print the version, build and registry snapshot of this binary",
		Args:        noArgs,
		Annotations: map[string]string{formatsAnnotation: formatTerminal + "," + formatJSON},
		RunE: func(*cobra.Command, []string) error {
			return a.runVersion()
		},
	}
}

func (a *app) runVersion() error {
	reg, err := a.loadRegistry()
	if err != nil {
		return err
	}
	snap := reg.Snapshot()
	v, c, d := a.deps.buildInfo()
	info := versionInfo{
		Version:               v,
		Commit:                c,
		Date:                  d,
		RegistrySnapshot:      snap.Version,
		RegistrySchemaVersion: snap.SchemaVersion,
		GoVersion:             a.deps.goVersion,
		OS:                    a.deps.goos,
		Arch:                  a.deps.goarch,
	}
	if a.format == formatJSON {
		return writeJSON(a.stdout, info)
	}
	lines := []string{
		"tokenhound " + info.Version,
		"commit " + info.Commit,
		"date " + info.Date,
		"registry " + info.RegistrySnapshot,
		"registry schema " + strconv.Itoa(info.RegistrySchemaVersion),
		"go " + info.GoVersion + " " + info.OS + "/" + info.Arch,
	}
	return writeOut(a.stdout, []byte(asciiText(strings.Join(lines, "\n")+"\n")))
}
