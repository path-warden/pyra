package contracts

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// This file reads package names and dependencies from build manifests
// (REQ-304): go.mod, package.json, pyproject.toml, requirements*.txt,
// Cargo.toml, and pom.xml (a single module plus a local parent). Nothing is
// resolved against a registry and no build tool runs.

// Package is a name a member's manifest declares.
type Package struct {
	Repo      string `json:"repo"`
	Ecosystem string `json:"ecosystem"` // go|npm|pypi|cargo|maven
	Name      string `json:"name"`
	File      string `json:"file"`
	Line      int    `json:"line"`
}

// Dependency is a dependency a member's manifest declares.
type Dependency struct {
	Repo      string `json:"repo"`
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	File      string `json:"file"`
	Line      int    `json:"line"`
}

// readPackages reads every manifest among files.
func readPackages(repo string, ops *codeintel.Ops, files []string) ([]Package, []Dependency, []string) {
	var pkgs []Package
	var deps []Dependency
	var diags []string
	for _, rel := range files {
		base := path.Base(rel)
		var reader func(repo, rel, text string) ([]Package, []Dependency, error)
		switch {
		case base == "go.mod":
			reader = readGoMod
		case base == "package.json":
			reader = readPackageJSON
		case base == "pyproject.toml":
			reader = readPyproject
		case strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt"):
			reader = readRequirements
		case base == "Cargo.toml":
			reader = readCargo
		case base == "pom.xml":
			reader = func(repo, rel, text string) ([]Package, []Dependency, error) {
				return readPom(ops, repo, rel, text)
			}
		default:
			continue
		}
		b, err := readMemberFile(ops, rel)
		if err != nil {
			continue
		}
		p, d, err := reader(repo, rel, string(b))
		if err != nil {
			diags = append(diags, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		pkgs = append(pkgs, p...)
		deps = append(deps, d...)
	}
	sort.SliceStable(pkgs, func(i, j int) bool {
		return pkgKey(pkgs[i].Ecosystem, pkgs[i].Name, pkgs[i].File) < pkgKey(pkgs[j].Ecosystem, pkgs[j].Name, pkgs[j].File)
	})
	sort.SliceStable(deps, func(i, j int) bool {
		a, b := deps[i], deps[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return pkgKey(a.Ecosystem, a.Name, "") < pkgKey(b.Ecosystem, b.Name, "")
	})
	return pkgs, deps, diags
}

func pkgKey(eco, name, file string) string { return eco + "\x00" + name + "\x00" + file }

// lineOf returns the 1-based line of the first occurrence of needle (1 when
// absent).
func lineOf(text, needle string) int {
	i := strings.Index(text, needle)
	if i < 0 {
		return 1
	}
	return strings.Count(text[:i], "\n") + 1
}

func readGoMod(repo, rel, text string) ([]Package, []Dependency, error) {
	var pkgs []Package
	var deps []Dependency
	inRequire := false
	sc := bufio.NewScanner(strings.NewReader(text))
	line := 0
	for sc.Scan() {
		line++
		l := strings.TrimSpace(sc.Text())
		if i := strings.Index(l, "//"); i >= 0 {
			l = strings.TrimSpace(l[:i])
		}
		f := strings.Fields(l)
		switch {
		case len(f) == 0:
		case inRequire && f[0] == ")":
			inRequire = false
		case inRequire:
			deps = append(deps, Dependency{Repo: repo, Ecosystem: "go", Name: strings.Trim(f[0], `"`), File: rel, Line: line})
		case f[0] == "module" && len(f) >= 2:
			pkgs = append(pkgs, Package{Repo: repo, Ecosystem: "go", Name: strings.Trim(f[1], `"`), File: rel, Line: line})
		case f[0] == "require" && len(f) >= 2 && f[1] == "(":
			inRequire = true
		case f[0] == "require" && len(f) >= 2:
			deps = append(deps, Dependency{Repo: repo, Ecosystem: "go", Name: strings.Trim(f[1], `"`), File: rel, Line: line})
		}
	}
	return pkgs, deps, sc.Err()
}

func readPackageJSON(repo, rel, text string) ([]Package, []Dependency, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, nil, err
	}
	var pkgs []Package
	var deps []Dependency
	var name string
	if json.Unmarshal(raw["name"], &name) == nil && name != "" {
		pkgs = append(pkgs, Package{Repo: repo, Ecosystem: "npm", Name: name, File: rel, Line: lineOf(text, `"name"`)})
	}
	for _, section := range []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"} {
		var m map[string]any
		if json.Unmarshal(raw[section], &m) != nil {
			continue
		}
		for _, d := range sortedKeys(m) {
			deps = append(deps, Dependency{Repo: repo, Ecosystem: "npm", Name: d, File: rel, Line: lineOf(text, `"`+d+`"`)})
		}
	}
	return pkgs, deps, nil
}

var pep508Name = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)`)

// pypiName normalizes a Python distribution name (PEP 503).
func pypiName(s string) string {
	return strings.ToLower(regexp.MustCompile(`[-_.]+`).ReplaceAllString(s, "-"))
}

func readPyproject(repo, rel, text string) ([]Package, []Dependency, error) {
	var doc map[string]any
	if err := toml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, nil, err
	}
	var pkgs []Package
	var deps []Dependency
	addDep := func(spec string) {
		if m := pep508Name.FindStringSubmatch(spec); m != nil && strings.ToLower(m[1]) != "python" {
			deps = append(deps, Dependency{Repo: repo, Ecosystem: "pypi", Name: pypiName(m[1]), File: rel, Line: lineOf(text, m[1])})
		}
	}
	project, _ := doc["project"].(map[string]any)
	if n, _ := project["name"].(string); n != "" {
		pkgs = append(pkgs, Package{Repo: repo, Ecosystem: "pypi", Name: pypiName(n), File: rel, Line: lineOf(text, "name")})
	}
	if list, ok := project["dependencies"].([]any); ok {
		for _, d := range list {
			if s, ok := d.(string); ok {
				addDep(s)
			}
		}
	}
	if opt, ok := project["optional-dependencies"].(map[string]any); ok {
		for _, g := range sortedKeys(opt) {
			if list, ok := opt[g].([]any); ok {
				for _, d := range list {
					if s, ok := d.(string); ok {
						addDep(s)
					}
				}
			}
		}
	}
	tool, _ := doc["tool"].(map[string]any)
	poetry, _ := tool["poetry"].(map[string]any)
	if n, _ := poetry["name"].(string); n != "" && len(pkgs) == 0 {
		pkgs = append(pkgs, Package{Repo: repo, Ecosystem: "pypi", Name: pypiName(n), File: rel, Line: lineOf(text, "name")})
	}
	sections := []map[string]any{}
	if d, ok := poetry["dependencies"].(map[string]any); ok {
		sections = append(sections, d)
	}
	if d, ok := poetry["dev-dependencies"].(map[string]any); ok {
		sections = append(sections, d)
	}
	if groups, ok := poetry["group"].(map[string]any); ok {
		for _, g := range sortedKeys(groups) {
			if gm, ok := groups[g].(map[string]any); ok {
				if d, ok := gm["dependencies"].(map[string]any); ok {
					sections = append(sections, d)
				}
			}
		}
	}
	for _, s := range sections {
		for _, name := range sortedKeys(s) {
			addDep(name)
		}
	}
	return pkgs, deps, nil
}

func readRequirements(repo, rel, text string) ([]Package, []Dependency, error) {
	var deps []Dependency
	sc := bufio.NewScanner(strings.NewReader(text))
	line := 0
	for sc.Scan() {
		line++
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "-") {
			continue
		}
		if m := pep508Name.FindStringSubmatch(l); m != nil {
			deps = append(deps, Dependency{Repo: repo, Ecosystem: "pypi", Name: pypiName(m[1]), File: rel, Line: line})
		}
	}
	return nil, deps, sc.Err()
}

func readCargo(repo, rel, text string) ([]Package, []Dependency, error) {
	var doc map[string]any
	if err := toml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, nil, err
	}
	var pkgs []Package
	var deps []Dependency
	if p, ok := doc["package"].(map[string]any); ok {
		if n, _ := p["name"].(string); n != "" {
			pkgs = append(pkgs, Package{Repo: repo, Ecosystem: "cargo", Name: n, File: rel, Line: lineOf(text, "name")})
		}
	}
	for _, section := range []string{"dependencies", "dev-dependencies", "build-dependencies"} {
		m, ok := doc[section].(map[string]any)
		if !ok {
			continue
		}
		for _, key := range sortedKeys(m) {
			name := key
			if t, ok := m[key].(map[string]any); ok {
				if real, _ := t["package"].(string); real != "" {
					name = real // renamed dependency
				}
			}
			deps = append(deps, Dependency{Repo: repo, Ecosystem: "cargo", Name: name, File: rel, Line: lineOf(text, key)})
		}
	}
	return pkgs, deps, nil
}

type pomProject struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Parent     struct {
		GroupID      string `xml:"groupId"`
		ArtifactID   string `xml:"artifactId"`
		RelativePath string `xml:"relativePath"`
	} `xml:"parent"`
	Dependencies struct {
		Dependency []struct {
			GroupID    string `xml:"groupId"`
			ArtifactID string `xml:"artifactId"`
		} `xml:"dependency"`
	} `xml:"dependencies"`
}

func readPom(ops *codeintel.Ops, repo, rel, text string) ([]Package, []Dependency, error) {
	var p pomProject
	if err := xml.Unmarshal([]byte(text), &p); err != nil {
		return nil, nil, err
	}
	group := p.GroupID
	if group == "" {
		group = p.Parent.GroupID
	}
	if group == "" {
		// Inherit from a local parent pom (default ../pom.xml).
		rp := p.Parent.RelativePath
		if rp == "" {
			rp = "../pom.xml"
		}
		if !strings.HasSuffix(rp, ".xml") {
			rp = path.Join(rp, "pom.xml")
		}
		if b, err := readMemberFile(ops, path.Join(path.Dir(rel), rp)); err == nil {
			var parent pomProject
			if xml.Unmarshal(b, &parent) == nil {
				group = parent.GroupID
				if group == "" {
					group = parent.Parent.GroupID
				}
			}
		}
	}
	var pkgs []Package
	if group != "" && p.ArtifactID != "" {
		pkgs = append(pkgs, Package{Repo: repo, Ecosystem: "maven", Name: group + ":" + p.ArtifactID, File: rel, Line: lineOf(text, "<artifactId>")})
	}
	var deps []Dependency
	for _, d := range p.Dependencies.Dependency {
		g := d.GroupID
		if g == "${project.groupId}" {
			g = group
		}
		if g == "" || d.ArtifactID == "" {
			continue
		}
		deps = append(deps, Dependency{Repo: repo, Ecosystem: "maven", Name: g + ":" + d.ArtifactID, File: rel, Line: lineOf(text, "<artifactId>"+d.ArtifactID+"</artifactId>")})
	}
	return pkgs, deps, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
