package codeintel

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LanguageCoverage is one language present in a repository, with its coverage
// tier and file count (OKF-N3GWW3KZRC56 REQ-504).
type LanguageCoverage struct {
	Language string `json:"language"`
	Tier     string `json:"tier"`
	Files    int    `json:"files"`
}

// unparsedExtensions names common programming languages the registry does not
// parse, so their files are counted as unparsed rather than ignored. Files in
// these languages still reach git intelligence (REQ-507).
var unparsedExtensions = map[string]string{
	".cs": "csharp", ".php": "php", ".rb": "ruby", ".swift": "swift", ".scala": "scala",
	".sc": "scala", ".dart": "dart", ".m": "objc", ".mm": "objcpp", ".lua": "lua",
	".pl": "perl", ".pm": "perl", ".r": "r", ".jl": "julia", ".ex": "elixir", ".exs": "elixir",
	".erl": "erlang", ".hs": "haskell", ".clj": "clojure", ".fs": "fsharp", ".vb": "vb",
	".groovy": "groovy", ".zig": "zig", ".nim": "nim",
	".ml": "ocaml", ".vue": "vue", ".svelte": "svelte", ".jsx": "javascript-jsx",
}

// LanguageOf returns the language of path and whether the registry parses it.
// src is needed only to classify ".h" headers and extensionless files (whose
// shebang can make them Bash), and may be nil otherwise. It returns "" for
// files that are not source code in a known language.
func (r *Registry) LanguageOf(path string, src []byte) (string, bool) {
	if lang, err := r.ForSource(path, src); err == nil {
		return lang.Name, true
	}
	if name, ok := unparsedExtensions[strings.ToLower(filepath.Ext(path))]; ok {
		return name, false
	}
	return "", false
}

// LanguageOfFile is LanguageOf for a file on disk: it reads the content that
// LanguageOf needs, the whole of a ".h" header or the first line of an
// extensionless file. A file it cannot read is judged by its name.
func (r *Registry) LanguageOfFile(path string) (string, bool) {
	var src []byte
	switch {
	case strings.EqualFold(filepath.Ext(path), ".h"):
		src, _ = os.ReadFile(path)
	case needsHead(path):
		src = readHead(path)
	}
	return r.LanguageOf(path, src)
}

// LanguageCoverage walks the working root (honoring .gitignore) and reports,
// for each source language present, its coverage tier and file count, sorted
// by language.
func (o *Ops) LanguageCoverage(ctx context.Context) ([]LanguageCoverage, error) {
	reg := o.eng.reg
	counts := map[string]int{}
	tiers := map[string]string{}
	err := o.WalkFiles(ctx, "", func(path, rel string) error {
		lang, parsed := reg.LanguageOfFile(path)
		if lang == "" {
			return nil
		}
		counts[lang]++
		if parsed {
			tiers[lang] = reg.CoverageTier(lang)
		} else {
			tiers[lang] = TierUnparsed
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]LanguageCoverage, 0, len(counts))
	for lang, n := range counts {
		out = append(out, LanguageCoverage{Language: lang, Tier: tiers[lang], Files: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Language < out[j].Language })
	return out, nil
}
