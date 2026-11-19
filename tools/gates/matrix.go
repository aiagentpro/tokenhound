package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/goccy/go-yaml"
)

// installMatrixFile lists the install channels; the README table is generated from it
// (Story 4.16) and the post-publish check installs every v1.0 row of it.
const installMatrixFile = "docs/data/install-matrix.yaml"

// Channel is one row of docs/data/install-matrix.yaml. The README generator
// (tools/readmegen, Story 4.16) validates the display fields; this tool reads the
// same file for the id, os, arch and scope.
type Channel struct {
	ID       string   `yaml:"id"`
	Name     string   `yaml:"name"`
	Commands []string `yaml:"commands"`
	Join     string   `yaml:"join"`
	Text     string   `yaml:"text"`
	OS       []string `yaml:"os"`
	Arch     []string `yaml:"arch"`
	Scope    string   `yaml:"scope"`
}

// V10Channels are the channels v1.0 ships; the matrix must list each of them as a
// v1.0 row. tools/readmegen is a main package and cannot be imported, so this is a
// copy of readmegen.V10Channels (Story 4.16); TestV10ChannelsMatchReadmegen fails when
// the two differ. winget, Nix and cargo-binstall join in Story 5.23.
var V10Channels = []string{"npm", "pypi", "homebrew", "scoop", "docker", "go", "github-action", "binaries"}

// ChannelMethods are the install methods scripts/post-publish-install.sh runs for a
// channel: npm runs npx, PyPI both uvx and pipx run, and so on. A v1.0 channel with no
// method fails the plan, so a new channel cannot ship without a post-publish check.
var ChannelMethods = map[string][]string{
	"npm":           {"npx"},
	"pypi":          {"uvx", "pipx"},
	"homebrew":      {"brew"},
	"scoop":         {"scoop"},
	"docker":        {"docker"},
	"go":            {"go-install"},
	"github-action": {"action"},
	"binaries":      {"download"},
}

// Runners are the GitHub-hosted runner labels per os/arch of the matrix.
var Runners = map[string]string{
	"linux/amd64":   "ubuntu-latest",
	"linux/arm64":   "ubuntu-24.04-arm",
	"macos/amd64":   "macos-15-intel",
	"macos/arm64":   "macos-latest",
	"windows/amd64": "windows-latest",
	"windows/arm64": "windows-11-arm",
}

// Leg is one install check: one method of one channel on one runner.
type Leg struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	Method  string `json:"method"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Runner  string `json:"runner"`
	// Version is set in a run's matrix (gates plan), which can hold several versions.
	Version string `json:"version,omitempty"`
}

func legID(channel, method, osName, arch string) string {
	return channel + "/" + method + "/" + osName + "/" + arch
}

// LoadMatrix reads the install matrix under root and requires every v1.0 channel.
func LoadMatrix(root string) ([]Channel, string) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(installMatrixFile)))
	if err != nil {
		return nil, "cannot read " + installMatrixFile
	}
	var doc struct {
		Channels []Channel `yaml:"channels"`
	}
	if yaml.UnmarshalWithOptions(data, &doc, yaml.DisallowUnknownField()) != nil {
		return nil, installMatrixFile + ": not valid YAML with a channels list"
	}
	for _, id := range V10Channels {
		if !slices.ContainsFunc(doc.Channels, func(c Channel) bool { return c.ID == id && c.Scope == "v1.0" }) {
			return nil, fmt.Sprintf("%s: the v1.0 channel %q is missing", installMatrixFile, id)
		}
	}
	return doc.Channels, ""
}

// Legs expands every v1.0 row into one leg per method, os and arch, in matrix order.
func Legs(channels []Channel) ([]Leg, string) {
	var legs []Leg
	for _, c := range channels {
		if c.Scope != "v1.0" {
			continue
		}
		methods, ok := ChannelMethods[c.ID]
		if !ok {
			return nil, fmt.Sprintf("%s: v1.0 channel %q has no post-publish install method (tools/gates ChannelMethods)", installMatrixFile, c.ID)
		}
		if len(c.OS) == 0 || len(c.Arch) == 0 {
			return nil, fmt.Sprintf("%s: channel %q lists no os or arch", installMatrixFile, c.ID)
		}
		for _, m := range methods {
			for _, o := range c.OS {
				for _, a := range c.Arch {
					runner, ok := Runners[o+"/"+a]
					if !ok {
						return nil, fmt.Sprintf("%s: channel %q: no runner for %s/%s", installMatrixFile, c.ID, o, a)
					}
					legs = append(legs, Leg{ID: legID(c.ID, m, o, a), Channel: c.ID, Method: m, OS: o, Arch: a, Runner: runner})
				}
			}
		}
	}
	return legs, ""
}

func loadLegs(root string) ([]Leg, string) {
	channels, msg := LoadMatrix(root)
	if msg != "" {
		return nil, msg
	}
	return Legs(channels)
}
