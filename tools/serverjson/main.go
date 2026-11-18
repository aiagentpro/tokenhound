// Command serverjson renders the MCP registry manifest for a release and checks what
// the registry lists after publishing (Story 4.7).
//
// server.json at the repository root is a template: its version fields are never
// edited by hand. `render` sets the server version and every package version from the
// release version, validates the result against the MCP registry schema named in
// $schema (embedded here as server.schema.json) and writes it:
//
//   - npm `tokenhound`: version X.Y.Z (the npm version is the tag version);
//   - PyPI `tokenhound`: the PEP 440 form, X.Y.Z, or X.Y.ZaN, bN, rcN for
//     X.Y.Z-alpha.N, -beta.N, -rc.N (the same mapping as dist/pypi/build_wheels.py);
//   - OCI `ghcr.io/aiagentpro/tokenhound`: the identifier carries the image tag X.Y.Z
//     and the package has no version field (the registry's OCI form).
//
// The template must list exactly these three packages, each with stdio transport and
// the single positional argument `mcp`, under the name io.github.aiagentpro/tokenhound.
//
// `verify` reads a registry API response for one server version
// (GET <registry>/v0.1/servers/<name>/versions/<version>) and fails unless it lists
// the name, the version and the three packages exactly as `render` produces them.
//
// Usage:
//
//	go run ./tools/serverjson render -version X.Y.Z [-in server.json] [-o out.json]
//	go run ./tools/serverjson verify -version X.Y.Z [-in server.json] response.json
//
// Exit codes: 0 rendered or verified, 1 the template, the rendered manifest or the
// registry response is wrong (the field is named), 2 usage or unreadable input.
package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Name is the server name; the npm mcpName, the PyPI README mcp-name line and the
// OCI label io.modelcontextprotocol.server.name prove ownership of it.
const Name = "io.github.aiagentpro/tokenhound"

// Package identifiers the manifest must list.
const (
	npmIdentifier  = "tokenhound"
	pypiIdentifier = "tokenhound"
	ociImage       = "ghcr.io/aiagentpro/tokenhound"
)

// DefaultTemplate is the manifest template, relative to the repository root.
const DefaultTemplate = "server.json"

//go:embed server.schema.json
var schemaJSON []byte

var (
	semver     = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z.-]+))?$`)
	pep440Pre  = regexp.MustCompile(`^(alpha|beta|rc)\.(0|[1-9][0-9]*)$`)
	pep440Kind = map[string]string{"alpha": "a", "beta": "b", "rc": "rc"}
)

// Server is the subset of the registry's ServerDetail that server.json uses. Unknown
// template fields are rejected, so a new field is added here on purpose.
type Server struct {
	Schema      string     `json:"$schema"`
	Name        string     `json:"name"`
	Title       string     `json:"title,omitempty"`
	Description string     `json:"description"`
	Repository  Repository `json:"repository"`
	Version     string     `json:"version"`
	Packages    []Package  `json:"packages"`
}

// Repository is the source repository of the server.
type Repository struct {
	URL    string `json:"url"`
	Source string `json:"source"`
}

// Package is one installable package of the server.
type Package struct {
	RegistryType     string     `json:"registryType"`
	RegistryBaseURL  string     `json:"registryBaseUrl,omitempty"`
	Identifier       string     `json:"identifier"`
	Version          string     `json:"version,omitempty"`
	RuntimeHint      string     `json:"runtimeHint,omitempty"`
	Transport        Transport  `json:"transport"`
	RuntimeArguments []Argument `json:"runtimeArguments,omitempty"`
	PackageArguments []Argument `json:"packageArguments,omitempty"`
}

// Transport is a package's transport.
type Transport struct {
	Type string `json:"type"`
}

// Argument is a runtime or package argument.
type Argument struct {
	Type      string           `json:"type"`
	Name      string           `json:"name,omitempty"`
	Value     string           `json:"value,omitempty"`
	Variables map[string]Input `json:"variables,omitempty"`
}

// Input is a value the client asks the user for ({name} in an argument value).
type Input struct {
	Description string `json:"description,omitempty"`
	IsRequired  bool   `json:"isRequired,omitempty"`
	Format      string `json:"format,omitempty"`
}

// The OCI package mounts the user's workspace at /src, where the server scans: the
// container sees nothing else.
const (
	workspaceVar   = "workspace"
	workspaceValue = "{" + workspaceVar + "}:/src"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// problem is an error this tool builds itself, so its text never carries foreign
// error text (AD-3 errtext); a usage problem exits 2, any other 1.
type problem struct {
	msg   string
	usage bool
}

func (p *problem) Error() string { return p.msg }

func fail(format string, a ...any) error { return &problem{msg: fmt.Sprintf(format, a...)} }

func usageFail(format string, a ...any) error {
	return &problem{msg: fmt.Sprintf(format, a...), usage: true}
}

func run(args []string, stdout, stderr io.Writer) int {
	const usage = "usage: serverjson render -version X.Y.Z [-in server.json] [-o out.json] | verify -version X.Y.Z [-in server.json] response.json"
	if len(args) == 0 || (args[0] != "render" && args[0] != "verify") {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet("serverjson "+cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	version := fs.String("version", "", "release version X.Y.Z (no leading v)")
	in := fs.String("in", DefaultTemplate, "server.json template")
	out := fs.String("o", "", "output file (render; default stdout)")
	if err := fs.Parse(args[1:]); err != nil {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	if *version == "" || (cmd == "render" && fs.NArg() != 0) || (cmd == "verify" && fs.NArg() != 1) {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	err := func() error {
		tmpl, err := os.ReadFile(*in)
		if err != nil {
			return usageFail("cannot read %s", *in)
		}
		rendered, err := Render(tmpl, *version)
		if err != nil {
			return err
		}
		if cmd == "render" {
			if *out == "" {
				if _, err := stdout.Write(rendered); err != nil {
					return usageFail("cannot write the manifest to stdout")
				}
				return nil
			}
			if err := os.WriteFile(*out, rendered, 0o644); err != nil { //nolint:gosec // a public manifest
				return usageFail("cannot write %s", *out)
			}
			return nil
		}
		resp, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return usageFail("cannot read %s", fs.Arg(0))
		}
		if err := Verify(resp, rendered); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "serverjson: the registry lists %s %s with the npm, PyPI and OCI packages\n", Name, *version)
		return nil
	}()
	if err != nil {
		var p *problem
		if !errors.As(err, &p) {
			_, _ = fmt.Fprintln(stderr, "serverjson: failed")
			return 1
		}
		_, _ = fmt.Fprintln(stderr, "serverjson: "+p.msg)
		if p.usage {
			return 2
		}
		return 1
	}
	return 0
}

// PEP440 maps a release version to its PyPI version.
func PEP440(version string) (string, error) {
	m := semver.FindStringSubmatch(version)
	if m == nil {
		return "", fail("version %q is not X.Y.Z or X.Y.Z-<pre-release> (no leading v, no build metadata)", version)
	}
	base := m[1] + "." + m[2] + "." + m[3]
	if m[4] == "" {
		return base, nil
	}
	p := pep440Pre.FindStringSubmatch(m[4])
	if p == nil {
		return "", fail("version %q has no PyPI mapping; pre-releases are -alpha.N, -beta.N or -rc.N", version)
	}
	return base + pep440Kind[p[1]] + p[2], nil
}

// Render returns the manifest for version: the template with every version set,
// checked against the fixed package set and validated against the embedded schema.
func Render(tmpl []byte, version string) ([]byte, error) {
	pyVersion, err := PEP440(version)
	if err != nil {
		return nil, err
	}
	var s Server
	dec := json.NewDecoder(bytes.NewReader(tmpl))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fail("template is not valid JSON, or has a field this tool does not know (add it to Server on purpose)")
	}
	if err := checkTemplate(&s); err != nil {
		return nil, err
	}
	s.Version = version
	for i := range s.Packages {
		p := &s.Packages[i]
		switch p.RegistryType {
		case "npm":
			p.Version = version
		case "pypi":
			p.Version = pyVersion
		case "oci":
			p.Identifier = ociImage + ":" + version
		}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, fail("cannot encode the manifest")
	}
	data = append(data, '\n')
	if err := Validate(data); err != nil {
		return nil, err
	}
	return data, nil
}

// checkTemplate requires the name, the schema and exactly the npm, PyPI and OCI
// packages with stdio transport and the single argument mcp.
func checkTemplate(s *Server) error {
	if s.Name != Name {
		return fail("name is %q, want %q", s.Name, Name)
	}
	want := map[string]string{"npm": npmIdentifier, "pypi": pypiIdentifier, "oci": ociImage}
	seen := map[string]bool{}
	for i, p := range s.Packages {
		ident, ok := want[p.RegistryType]
		if !ok {
			return fail("packages[%d]: registryType %q is not npm, pypi or oci", i, p.RegistryType)
		}
		if seen[p.RegistryType] {
			return fail("packages[%d]: a second %s package", i, p.RegistryType)
		}
		seen[p.RegistryType] = true
		got := p.Identifier
		if p.RegistryType == "oci" {
			got = imageName(got)
			if p.Version != "" {
				return fail("packages[%d]: an oci package carries its tag in identifier, not in version", i)
			}
		}
		if got != ident {
			return fail("packages[%d]: %s identifier is %q, want %q", i, p.RegistryType, p.Identifier, ident)
		}
		if p.Transport.Type != "stdio" {
			return fail("packages[%d]: %s transport is %q, want stdio", i, p.RegistryType, p.Transport.Type)
		}
		if a := p.PackageArguments; len(a) != 1 || a[0].Type != "positional" || a[0].Value != "mcp" || a[0].Name != "" || len(a[0].Variables) != 0 {
			return fail("packages[%d]: %s packageArguments must be the single positional argument mcp", i, p.RegistryType)
		}
		if p.RegistryType == "oci" && !mountsWorkspace(p.RuntimeArguments) {
			return fail("packages[%d]: oci runtimeArguments must mount the workspace: named -v with value %q and a required %s variable", i, workspaceValue, workspaceVar)
		}
	}
	for _, rt := range []string{"npm", "pypi", "oci"} {
		if !seen[rt] {
			return fail("packages: no %s package", rt)
		}
	}
	return nil
}

// mountsWorkspace reports whether the runtime arguments hold `-v {workspace}:/src`
// with a required workspace variable.
func mountsWorkspace(args []Argument) bool {
	for _, a := range args {
		if a.Type == "named" && a.Name == "-v" && a.Value == workspaceValue {
			if v, ok := a.Variables[workspaceVar]; ok && v.IsRequired {
				return true
			}
		}
	}
	return false
}

// imageName strips a :tag from an image reference (a colon after the last slash).
func imageName(ref string) string {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i]
	}
	return ref
}

// Validate checks a manifest against the embedded registry schema, whose $id must
// equal the manifest's $schema.
func Validate(manifest []byte) error {
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return fail("the embedded schema does not compile")
	}
	id, _ := schemaDoc.(map[string]any)["$id"].(string)
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(manifest))
	if err != nil {
		return fail("manifest is not JSON")
	}
	m, ok := doc.(map[string]any)
	if !ok {
		return fail("manifest is not a JSON object")
	}
	if got, _ := m["$schema"].(string); got != id {
		return fail("$schema is %q; the embedded registry schema is %q (update tools/serverjson/server.schema.json together with $schema)", got, id)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(id, schemaDoc); err != nil {
		return fail("the embedded schema does not compile")
	}
	sch, err := c.Compile(id)
	if err != nil {
		return fail("the embedded schema does not compile")
	}
	if err := sch.Validate(doc); err != nil {
		return fail("manifest does not match %s at %s", id, schemaLocation(err))
	}
	return nil
}

// schemaLocation names where validation failed: the instance path and the schema
// keyword of the deepest cause (no error text).
func schemaLocation(err error) string {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return "an unknown location"
	}
	for len(ve.Causes) > 0 {
		ve = ve.Causes[0]
	}
	where := "/" + strings.Join(ve.InstanceLocation, "/")
	if ve.ErrorKind != nil {
		if kw := ve.ErrorKind.KeywordPath(); len(kw) > 0 {
			return where + " (" + strings.Join(kw, "/") + ")"
		}
	}
	return where
}

// registryResponse is the registry API's answer for one server version.
type registryResponse struct {
	Server *Server         `json:"server"`
	Meta   json.RawMessage `json:"_meta"`
}

// Verify checks that a registry response lists the rendered manifest's name, version
// and packages (registry type, identifier and version).
func Verify(response, rendered []byte) error {
	var want Server
	if err := json.Unmarshal(rendered, &want); err != nil {
		return fail("rendered manifest is not JSON")
	}
	var r registryResponse
	if err := json.Unmarshal(response, &r); err != nil || r.Server == nil {
		return fail("registry response has no server object")
	}
	got := r.Server
	if got.Name != want.Name {
		return fail("registry lists name %q, want %q", got.Name, want.Name)
	}
	if got.Version != want.Version {
		return fail("registry lists version %q, want %q", got.Version, want.Version)
	}
	type key struct{ rt, ident, version string }
	listed := map[key]bool{}
	for _, p := range got.Packages {
		listed[key{p.RegistryType, p.Identifier, p.Version}] = true
	}
	for _, p := range want.Packages {
		if !listed[key{p.RegistryType, p.Identifier, p.Version}] {
			v := p.Version
			if v == "" {
				v = "(none)"
			}
			return fail("registry does not list the %s package %s version %s", p.RegistryType, p.Identifier, v)
		}
	}
	if len(got.Packages) != len(want.Packages) {
		return fail("registry lists %d packages, want %d", len(got.Packages), len(want.Packages))
	}
	return nil
}
