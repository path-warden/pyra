package gitint

import (
	"strings"

	"github.com/chasedputnam/pyra/internal/gitexec"
)

// fileDelta is one file's line change within a commit. Binary rows count 0.
type fileDelta struct {
	Path    string
	Added   int
	Deleted int
}

// commitRec is one parsed commit from the history walk.
type commitRec struct {
	SHA     string
	Author  string
	TS      int64 // committer/author unix timestamp (%ct)
	Subject string
	Files   []fileDelta
}

// Record/field separators embedded in the git log format (unlikely to appear in
// author names or paths).
const (
	recSep   = "\x1e"
	fieldSep = "\x1f"
)

// gitLogFormat requests one record-separated header per commit carrying
// sha / author name / committer timestamp, followed by --numstat rows.
const gitLogFormat = "--format=" + recSep + "%H" + fieldSep + "%an" + fieldSep + "%ct" + fieldSep + "%s"

// walk runs one bounded `git log --numstat` over root, from rev or from HEAD
// when rev is empty, and returns the parsed records, the anchor timestamp asOf
// (the max commit ts = the starting commit's time), and whether the walk hit
// the window cap. The error is the failed git read: not a repository, a
// revision that does not exist, or objects that a partial clone lacks.
func walk(root string, window int, rev string) (recs []commitRec, asOf int64, capped bool, err error) {
	args := []string{"log", "-n" + itoa(window), "--no-merges", "--no-renames", "--date-order", gitLogFormat, "--numstat"}
	if rev != "" {
		args = append(args, rev, "--")
	}
	out, err := gitexec.Runner{Dir: root}.Output(args...)
	if err != nil {
		return nil, 0, false, err
	}
	recs = parseLog(string(out))
	for _, r := range recs {
		if r.TS > asOf {
			asOf = r.TS
		}
	}
	return recs, asOf, len(recs) >= window, nil
}

// parseLog parses `git log <gitLogFormat> --numstat` output into records. Pure
// (no subprocess) so it is unit-testable without a repository.
func parseLog(raw string) []commitRec {
	var recs []commitRec
	for _, block := range strings.Split(raw, recSep) {
		block = strings.TrimLeft(block, "\n")
		if block == "" {
			continue
		}
		lines := strings.Split(block, "\n")
		header := strings.SplitN(lines[0], fieldSep, 4)
		if len(header) < 3 {
			continue
		}
		rec := commitRec{
			SHA:    header[0],
			Author: header[1],
			TS:     int64(atoiOrZero(strings.TrimSpace(header[2]))),
		}
		if len(header) == 4 {
			rec.Subject = header[3]
		}
		for _, line := range lines[1:] {
			if line = strings.TrimSpace(line); line == "" {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) != 3 {
				continue
			}
			rec.Files = append(rec.Files, fileDelta{
				Path:    parts[2],
				Added:   atoiOrZero(parts[0]), // "-" (binary) → 0
				Deleted: atoiOrZero(parts[1]),
			})
		}
		recs = append(recs, rec)
	}
	return recs
}
