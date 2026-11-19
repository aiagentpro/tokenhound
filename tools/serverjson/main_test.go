package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var repoRoot = filepath.Join("..", "..")

func repoTemplate(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, DefaultTemplate))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func render(t *testing.T, version string) Server {
	t.Helper()
	data, err := Render(repoTemplate(t), version)
	if err != nil {
		t.Fatalf("Render(%s): %v", version, err)
	}
	var s Server
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func pkg(t *testing.T, s Server, registryType string) Package {
	t.Helper()
	for _, p := range s.Packages {
		if p.RegistryType == registryType {
			return p
		}
	}
	t.Fatalf("no %s package in %+v", registryType, s.Packages)
	return Package{}
}

// TestRenderRelease: version 1.2.3 lands in the server and all three packages, and the
// output validates against the schema URL in $schema (Render validates it).
func TestRenderRelease(t *testing.T) {
	s := render(t, "1.2.3")
	if s.Name != Name || s.Version != "1.2.3" {
		t.Fatalf("name, version = %q, %q", s.Name, s.Version)
	}
	if len(s.Packages) != 3 {
		t.Fatalf("got %d packages, want 3", len(s.Packages))
	}
	npm, pypi, oci := pkg(t, s, "npm"), pkg(t, s, "pypi"), pkg(t, s, "oci")
	if npm.Identifier != "tokenhound" || npm.Version != "1.2.3" || npm.RegistryBaseURL != "https://registry.npmjs.org" {
		t.Errorf("npm package = %+v", npm)
	}
	if pypi.Identifier != "tokenhound" || pypi.Version != "1.2.3" || pypi.RegistryBaseURL != "https://pypi.org" {
		t.Errorf("pypi package = %+v", pypi)
	}
	if oci.Identifier != "ghcr.io/aiagentpro/tokenhound:1.2.3" || oci.Version != "" {
		t.Errorf("oci package = %+v", oci)
	}
	var mount *Argument
	for i, a := range oci.RuntimeArguments {
		if a.Name == "-v" {
			mount = &oci.RuntimeArguments[i]
		}
	}
	if mount == nil || mount.Type != "named" || mount.Value != "{workspace}:/src" ||
		!mount.Variables["workspace"].IsRequired || mount.Variables["workspace"].Format != "filepath" {
		t.Errorf("oci workspace mount = %+v, want named -v {workspace}:/src with a required filepath variable", mount)
	}
	for _, p := range s.Packages {
		if p.Transport.Type != "stdio" {
			t.Errorf("%s transport = %q", p.RegistryType, p.Transport.Type)
		}
		if len(p.PackageArguments) != 1 || p.PackageArguments[0].Value != "mcp" || p.PackageArguments[0].Type != "positional" {
			t.Errorf("%s packageArguments = %+v", p.RegistryType, p.PackageArguments)
		}
	}
	data, _ := Render(repoTemplate(t), "1.2.3")
	if err := Validate(data); err != nil {
		t.Errorf("Validate: %v", err)
	}
	if bytes.Contains(data, []byte("0.0.0")) {
		t.Errorf("a template version survived rendering:\n%s", data)
	}
}

func TestRenderPrerelease(t *testing.T) {
	s := render(t, "1.3.0-rc.2")
	if s.Version != "1.3.0-rc.2" || pkg(t, s, "npm").Version != "1.3.0-rc.2" {
		t.Errorf("server or npm version wrong: %+v", s)
	}
	if v := pkg(t, s, "pypi").Version; v != "1.3.0rc2" {
		t.Errorf("pypi version = %q, want 1.3.0rc2", v)
	}
	if id := pkg(t, s, "oci").Identifier; id != "ghcr.io/aiagentpro/tokenhound:1.3.0-rc.2" {
		t.Errorf("oci identifier = %q", id)
	}
}

func TestPEP440(t *testing.T) {
	for in, want := range map[string]string{
		"1.2.3": "1.2.3", "0.1.0": "0.1.0", "1.0.0-alpha.1": "1.0.0a1", "1.0.0-beta.0": "1.0.0b0", "2.0.0-rc.10": "2.0.0rc10",
	} {
		if got, err := PEP440(in); err != nil || got != want {
			t.Errorf("PEP440(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "v1.2.3", "1.2", "1.2.3+abc", "0.3.1-snapshot+8793ca9", "1.2.3-dev.1", "01.2.3", "1.2.3-rc"} {
		if got, err := PEP440(in); err == nil {
			t.Errorf("PEP440(%q) = %q, want an error", in, got)
		}
	}
}

func TestRenderTemplateErrors(t *testing.T) {
	base := string(repoTemplate(t))
	cases := []struct {
		name, tmpl, want string
	}{
		{"wrong name", strings.Replace(base, `"name": "io.github.aiagentpro/tokenhound"`, `"name": "io.github.someone/tokenhound"`, 1), "name is"},
		{"unknown field", strings.Replace(base, `"title": "TokenHound",`, `"title": "TokenHound", "website": "x",`, 1), "has a field this tool does not know"},
		{"no pypi package", strings.Replace(base, `"registryType": "pypi"`, `"registryType": "nuget"`, 1), `registryType "nuget"`},
		{"two npm packages", strings.Replace(base, `"registryType": "pypi"`, `"registryType": "npm"`, 1), "a second npm package"},
		{"wrong image", strings.Replace(base, "ghcr.io/aiagentpro/tokenhound:0.0.0", "docker.io/someone/tokenhound:0.0.0", 1), "oci identifier"},
		{"oci version field", strings.Replace(base, `"identifier": "ghcr.io/aiagentpro/tokenhound:0.0.0",`, `"identifier": "ghcr.io/aiagentpro/tokenhound", "version": "1.0.0",`, 1), "carries its tag in identifier"},
		{"wrong argument", strings.Replace(base, `"value": "mcp"`, `"value": "scan"`, 1), "single positional argument mcp"},
		{"wrong transport", strings.Replace(base, `"type": "stdio"`, `"type": "sse"`, 1), "transport is"},
		{"no workspace mount", strings.Replace(base, `"value": "{workspace}:/src"`, `"value": "/tmp:/src"`, 1), "must mount the workspace"},
		{"workspace not required", strings.Replace(base, `"isRequired": true`, `"isRequired": false`, 1), "must mount the workspace"},
		{"schema drift", strings.Replace(base, "2025-12-11", "2099-01-01", 1), "$schema is"},
		{"schema violation", strings.Replace(base, `"description": "Find leaked`, `"description": "`+strings.Repeat("x", 120)+` Find leaked`, 1), "does not match"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.tmpl == base {
				t.Fatal("replacement did not apply")
			}
			_, err := Render([]byte(tc.tmpl), "1.2.3")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Render error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
	if _, err := Render(repoTemplate(t), "v1.2.3"); err == nil {
		t.Error("Render accepted a leading v")
	}
}

// response wraps a manifest the way GET /v0.1/servers/<name>/versions/<v> returns it.
func response(t *testing.T, s Server) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"server": s,
		"_meta":  map[string]any{"io.modelcontextprotocol.registry/official": map[string]any{"status": "active", "isLatest": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestVerify(t *testing.T) {
	rendered, err := Render(repoTemplate(t), "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	good := render(t, "1.2.3")
	if err := Verify(response(t, good), rendered); err != nil {
		t.Fatalf("Verify(good) = %v", err)
	}
	older := render(t, "1.2.2")
	if err := Verify(response(t, older), rendered); err == nil || !strings.Contains(err.Error(), `registry lists version "1.2.2", want "1.2.3"`) {
		t.Errorf("Verify(older) = %v", err)
	}
	stalePyPI := render(t, "1.2.3")
	for i := range stalePyPI.Packages {
		if stalePyPI.Packages[i].RegistryType == "pypi" {
			stalePyPI.Packages[i].Version = "1.2.2"
		}
	}
	if err := Verify(response(t, stalePyPI), rendered); err == nil || !strings.Contains(err.Error(), "pypi package tokenhound version 1.2.3") {
		t.Errorf("Verify(stale pypi) = %v", err)
	}
	noOCI := render(t, "1.2.3")
	noOCI.Packages = noOCI.Packages[:2]
	if err := Verify(response(t, noOCI), rendered); err == nil || !strings.Contains(err.Error(), "oci package") {
		t.Errorf("Verify(no oci) = %v", err)
	}
	for _, bad := range []string{`{}`, `not json`, `{"servers":[]}`} {
		if err := Verify([]byte(bad), rendered); err == nil {
			t.Errorf("Verify(%s) = nil, want an error", bad)
		}
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "server.json")
	in := filepath.Join(repoRoot, DefaultTemplate)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"render", "-version", "1.2.3", "-in", in, "-o", out}, &stdout, &stderr); code != 0 {
		t.Fatalf("render = %d, stderr=%q", code, stderr.String())
	}
	rendered, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var s Server
	if err := json.Unmarshal(rendered, &s); err != nil {
		t.Fatal(err)
	}
	resp := filepath.Join(dir, "resp.json")
	if err := os.WriteFile(resp, response(t, s), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := run([]string{"verify", "-version", "1.2.3", "-in", in, resp}, &stdout, &stderr); code != 0 {
		t.Fatalf("verify = %d, stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"verify", "-version", "1.2.4", "-in", in, resp}, &stdout, &stderr); code != 1 {
		t.Errorf("verify mismatch = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), `want "1.2.4"`) {
		t.Errorf("mismatch message %q", stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"render", "-version", "1.2.3", "-in", in}, &stdout, &stderr); code != 0 || !bytes.Equal(stdout.Bytes(), rendered) {
		t.Errorf("render to stdout = %d, differs from -o output", code)
	}
	for _, args := range [][]string{
		nil, {"publish"}, {"render"}, {"render", "-version", "1.2.3", "extra"}, {"verify", "-version", "1.2.3"},
		{"render", "-version", "1.2.3", "-in", filepath.Join(dir, "missing.json")},
		{"verify", "-version", "1.2.3", "-in", in, filepath.Join(dir, "missing.json")},
	} {
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("run(%q) = %d, want 2", args, code)
		}
	}
	if code := run([]string{"render", "-version", "1.2.3-snapshot+abc", "-in", in}, &stdout, &stderr); code != 1 {
		t.Errorf("render of a snapshot version = %d, want 1", code)
	}
}

// TestOwnershipMarkers: the registry accepts the listing only when each package names
// the server: mcpName in the npm main package.json, an mcp-name line in the PyPI
// README (the PyPI description) and the io.modelcontextprotocol.server.name label on
// the image.
func TestOwnershipMarkers(t *testing.T) {
	read := func(rel string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	var npm struct {
		MCPName string `json:"mcpName"`
	}
	if err := json.Unmarshal([]byte(read("dist/npm/templates/main-package.json")), &npm); err != nil {
		t.Fatal(err)
	}
	if npm.MCPName != Name {
		t.Errorf("dist/npm/templates/main-package.json: mcpName = %q, want %q", npm.MCPName, Name)
	}
	if !strings.Contains(read("dist/pypi/tokenhound/README.md"), "mcp-name: "+Name) {
		t.Errorf("dist/pypi/tokenhound/README.md: no %q line", "mcp-name: "+Name)
	}
	label := regexp.MustCompile(`(?m)io\.modelcontextprotocol\.server\.name="([^"]*)"`)
	m := label.FindStringSubmatch(read("dist/docker/Dockerfile"))
	if m == nil || m[1] != Name {
		t.Errorf("dist/docker/Dockerfile: io.modelcontextprotocol.server.name label = %v, want %q", m, Name)
	}
}
