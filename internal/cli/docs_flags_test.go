package cli

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestReadmeFlagsExist enforces OKF-27TJ9XVBF6DY REQ-604: every `--flag` used in
// a README.md `pyra …` example exists on the command it is passed to.
func TestReadmeFlagsExist(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(here), "..", "..", "README.md")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	inFence := false
	lineNo := 0
	checked := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if !inFence || !strings.HasPrefix(line, "pyra ") {
			continue
		}
		if i := strings.Index(line, " #"); i >= 0 {
			line = line[:i]
		}
		for _, segment := range strings.FieldsFunc(line, func(r rune) bool { return r == '|' || r == '&' || r == ';' }) {
			fields := strings.Fields(strings.TrimSpace(segment))
			if len(fields) == 0 || fields[0] != "pyra" {
				continue
			}
			cmd, _, err := rootCmd.Find(fields[1:])
			if err != nil {
				t.Errorf("README.md:%d: %q does not resolve to a command: %v", lineNo, segment, err)
				continue
			}
			for _, field := range fields[1:] {
				if !strings.HasPrefix(field, "--") || field == "--" {
					continue
				}
				name := strings.TrimPrefix(field, "--")
				if i := strings.IndexByte(name, '='); i >= 0 {
					name = name[:i]
				}
				checked++
				if cmd.Flags().Lookup(name) == nil && cmd.InheritedFlags().Lookup(name) == nil {
					t.Errorf("README.md:%d: `%s` uses --%s, which `pyra %s --help` does not list", lineNo, strings.TrimSpace(segment), name, cmd.CommandPath()[len("pyra "):])
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no README flags were checked; the example parser is broken")
	}
}
