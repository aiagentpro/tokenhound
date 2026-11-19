package registry

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"io/fs"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Paths of the surface registry.
const (
	surfaceDir        = "surfaces"
	surfaceSchemaFile = "schema/surface.json"
	surfaceSchemaURL  = "https://github.com/aiagentpro/tokenhound/registry/schema/surface.json"

	// DetailUnknownParseFormat: the file names a parse format this binary does not
	// know, so the surface is skipped.
	DetailUnknownParseFormat = "unknown_parse_format"
)

// Parse formats a surface entry may name. Go parsers exist for some of them only;
// the surface source skips the others with a warning.
const (
	ParseJSON         = "json"
	ParseJSONC        = "jsonc"
	ParseTOML         = "toml"
	ParseYAML         = "yaml"
	ParseINI          = "ini"
	ParseDotenv       = "dotenv"
	ParseShellHistory = "shell-history"
	ParseJSONL        = "jsonl"
	ParseIPYNB        = "ipynb"
)

// parseFormats are the parse formats the schema accepts. A surface file naming any
// other is skipped with a warning, so an older binary can read a newer snapshot.
var parseFormats = knownSet(ParseJSON, ParseJSONC, ParseTOML, ParseYAML, ParseINI, ParseDotenv,
	ParseShellHistory, ParseJSONL, ParseIPYNB)

// ParseFormats returns the parse formats of the surface schema, sorted.
func ParseFormats() []string { return parseFormats.sorted() }

// Surface is one agent surface registry entry (registry/surfaces/<id>.yaml). Values
// returned by a Registry are deep copies.
type Surface struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Paths SurfacePaths `json:"paths"`
	// Parse is the file format, one of the Parse* constants.
	Parse string `json:"parse"`
	// Fields are the selectors naming the values that can hold a key.
	Fields        []string `json:"fields"`
	DocsURL       string   `json:"docs_url"`
	Note          string   `json:"note,omitempty"`
	TestedVersion string   `json:"tested_version,omitempty"`
	// Source is the file the entry was loaded from.
	Source string `json:"-"`
}

// SurfacePaths are the file patterns of a surface per operating system.
type SurfacePaths struct {
	MacOS   []string `json:"macos"`
	Linux   []string `json:"linux"`
	Windows []string `json:"windows"`
}

// For returns the patterns of a GOOS value ("darwin", "linux" or "windows"); any
// other value gives the Linux patterns.
func (p SurfacePaths) For(goos string) []string {
	switch goos {
	case "darwin":
		return p.MacOS
	case "windows":
		return p.Windows
	}
	return p.Linux
}

func (s Surface) clone() Surface {
	c := s
	c.Fields = slices.Clone(s.Fields)
	c.Paths = SurfacePaths{
		MacOS:   slices.Clone(s.Paths.MacOS),
		Linux:   slices.Clone(s.Paths.Linux),
		Windows: slices.Clone(s.Paths.Windows),
	}
	return c
}

// Surfaces returns every surface, sorted by id.
func (r *Registry) Surfaces() []Surface {
	out := make([]Surface, len(r.surfaces))
	for i, s := range r.surfaces {
		out[i] = s.clone()
	}
	return out
}

// Surface returns the surface with the given id.
func (r *Registry) Surface(id string) (Surface, bool) {
	i, ok := r.surfaceByID[id]
	if !ok {
		return Surface{}, false
	}
	return r.surfaces[i].clone(), true
}

// loadSurfaces loads registry/surfaces/*.yaml when the directory exists. A surface
// naming an unknown parse format is skipped with a warning. Other invalid files are
// issues.
func loadSurfaces(fsys fs.FS, iss *issues) ([]Surface, []Warning) {
	entries, err := fs.ReadDir(fsys, surfaceDir)
	if err != nil {
		return nil, nil
	}
	file := display(surfaceSchemaFile)
	data, ok := readFile(fsys, surfaceSchemaFile, file, iss)
	if !ok {
		return nil, nil
	}
	sch, err := compileSchema(surfaceSchemaURL, data)
	if err != nil {
		iss.add(file, 1, rootField, "invalid JSON Schema")
		return nil, nil
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, "_") || strings.HasPrefix(n, ".") {
			continue
		}
		if ext := path.Ext(n); ext == ".yaml" || ext == ".yml" {
			names = append(names, path.Join(surfaceDir, n))
		}
	}
	slices.Sort(names)
	var (
		out   []Surface
		warns []Warning
	)
	owner := map[string]string{}
	for _, name := range names {
		s, w, ok := loadSurfaceFile(fsys, name, sch, iss)
		if w != nil {
			warns = append(warns, *w)
		}
		if !ok {
			continue
		}
		if f, dup := owner[s.ID]; dup {
			iss.add(s.Source, 1, "id", "duplicate surface id "+strconv.Quote(s.ID)+" (already in "+f+")")
			continue
		}
		owner[s.ID] = s.Source
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Surface) int { return strings.Compare(a.ID, b.ID) })
	return out, warns
}

func loadSurfaceFile(fsys fs.FS, name string, sch *jsonschema.Schema, iss *issues) (Surface, *Warning, bool) {
	file := display(name)
	data, ok := readFile(fsys, name, file, iss)
	if !ok {
		return Surface{}, nil, false
	}
	doc, ok := parseYAML(data, file, iss)
	if !ok {
		return Surface{}, nil, false
	}
	// An unknown format is checked before schema validation, so a newer snapshot loads
	// in an older binary with the entry skipped.
	if w := checkKnown(parseFormats, dig(doc.Val, "parse"), file, DetailUnknownParseFormat); w != nil {
		return Surface{}, w, false
	}
	if !validate(sch, doc, file, iss) {
		return Surface{}, nil, false
	}
	var s Surface
	if !decodeStrict(doc, &s, file, iss) {
		return Surface{}, nil, false
	}
	s.Source = file
	before := len(*iss)
	add := func(loc []string, msg string) {
		iss.add(file, locate(doc.Body, loc), fieldPath(doc.Val, loc), msg)
	}
	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if s.ID != stem {
		add([]string{"id"}, "id "+strconv.Quote(s.ID)+" must equal the file name "+strconv.Quote(stem))
	}
	if len(s.Fields) == 0 && s.Parse != ParseShellHistory && s.Parse != ParseIPYNB {
		add([]string{"fields"}, "fields must name at least one selector for parse "+strconv.Quote(s.Parse))
	}
	if len(*iss) != before {
		return Surface{}, nil, false
	}
	return s, nil, true
}
