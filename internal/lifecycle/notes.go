package lifecycle

import (
	"embed"
	"errors"
	"fmt"
	"path"
	"strings"
)

//go:embed release-notes/*.txt
var releaseNotes embed.FS

var ErrNotesNotFound = errors.New("release notes not found")

func ReleaseNotes(version string) (string, error) {
	version = strings.TrimSpace(version)
	if version == "" || strings.Contains(version, "/") || strings.Contains(version, "\\") || version == "." || version == ".." {
		return "", ErrNotesNotFound
	}
	b, e := releaseNotes.ReadFile(path.Join("release-notes", version+".txt"))
	if e != nil {
		return "", fmt.Errorf("%w: %s", ErrNotesNotFound, version)
	}
	return string(b), nil
}

// WhatsNew is a descriptive alias for ReleaseNotes.
func WhatsNew(version string) (string, error) { return ReleaseNotes(version) }
func AvailableReleaseNotes() []string {
	entries, _ := releaseNotes.ReadDir("release-notes")
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			n := e.Name()
			if strings.HasSuffix(n, ".txt") {
				out = append(out, strings.TrimSuffix(n, ".txt"))
			}
		}
	}
	return out
}
