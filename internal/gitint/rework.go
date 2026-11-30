package gitint

import (
	"regexp"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/gitexec"
)

// reworkCommit is one commit as the rework walk reads it: more than the
// hotspot walk keeps, so that walk and every output built on it are unchanged
// (OKF-GRGF6NN9NVWE REQ-1501, design 3.14, decision A).
type reworkCommit struct {
	SHA      string   // full commit ID
	Author   string   // "Name <email>", as git log --author matches
	AuthorTS int64    // author time; rebasing rewrites committer times
	Subject  string   // first line, which isFixCommit reads
	Body     string   // the whole message, which a revert trailer is in
	Files    []string // paths, in numstat order
}

// bodyEnd ends the message in the rework walk's format, so a message of any
// number of lines parses.
const bodyEnd = "\x1d"

const reworkLogFormat = "--format=" + recSep + "%H" + fieldSep + "%an <%ae>" + fieldSep + "%at" + fieldSep + "%s" + fieldSep + "%B" + bodyEnd

// reworkWalk runs one bounded `git log --numstat` over root for the rework
// report, and reports whether it hit the window.
func reworkWalk(root string, window int) ([]reworkCommit, bool, error) {
	if window <= 0 {
		window = DefaultWindow
	}
	out, err := gitexec.Runner{Dir: root}.Output("log", "-n"+itoa(window), "--no-merges", "--no-renames", "--date-order", reworkLogFormat, "--numstat")
	if err != nil {
		return nil, false, err
	}
	commits := parseReworkLog(string(out))
	return commits, len(commits) >= window, nil
}

// parseReworkLog parses `git log <reworkLogFormat> --numstat` output.
func parseReworkLog(raw string) []reworkCommit {
	var out []reworkCommit
	for _, block := range strings.Split(raw, recSep) {
		header, stats, ok := strings.Cut(block, bodyEnd)
		if !ok {
			continue
		}
		f := strings.SplitN(header, fieldSep, 5)
		if len(f) != 5 {
			continue
		}
		c := reworkCommit{SHA: f[0], Author: f[1], AuthorTS: int64(atoiOrZero(strings.TrimSpace(f[2]))), Subject: f[3], Body: f[4]}
		for _, line := range strings.Split(stats, "\n") {
			if parts := strings.Split(strings.TrimSpace(line), "\t"); len(parts) == 3 {
				c.Files = append(c.Files, parts[2])
			}
		}
		out = append(out, c)
	}
	return out
}

// revertTrailer is the line `git revert` writes, with the reverted commit's
// full ID: 40 hex digits, or 64 in a SHA-256 repository (REQ-1502). An
// abbreviated ID does not count.
var revertTrailer = regexp.MustCompile(`This reverts commit ([0-9a-f]{64}|[0-9a-f]{40})\b`)

// revertedIDs returns the commits that c's message reverts.
func revertedIDs(c reworkCommit) []string {
	var ids []string
	for _, m := range revertTrailer.FindAllStringSubmatch(c.Body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// ModuleRework is one top-level module's counts: the matching authors' commits
// that touched it, how many of them a later commit reverted, and how many a
// later fix commit reworked there.
type ModuleRework struct {
	Module   string `json:"module"`
	Commits  int    `json:"commits"`
	Reverted int    `json:"reverted"`
	Reworked int    `json:"reworked"`
}

// ReworkTotals counts each matching commit once, whatever modules it touched.
type ReworkTotals struct {
	Commits  int `json:"commits"`
	Reverted int `json:"reverted"`
	Reworked int `json:"reworked"`
}

// ReworkReport is the rework report for one author pattern.
type ReworkReport struct {
	Author     string         `json:"author"`
	ReworkDays int            `json:"rework_days"`
	Window     int            `json:"window"`
	Capped     bool           `json:"capped"`
	Modules    []ModuleRework `json:"modules"`
	Total      ReworkTotals   `json:"total"`
}

// ReworkByModule walks root's history and reports, for each top-level module,
// the commits whose "Name <email>" author matches authorRe, how many were
// reverted, and how many were reworked within days (REQ-1501 to REQ-1503).
// window bounds the walk; 0 means DefaultWindow.
func ReworkByModule(root string, window int, authorRe *regexp.Regexp, days int) (ReworkReport, error) {
	if window <= 0 {
		window = DefaultWindow
	}
	commits, capped, err := reworkWalk(root, window)
	if err != nil {
		return ReworkReport{}, err
	}
	rep := reworkFrom(commits, authorRe, days)
	rep.Window, rep.Capped = window, capped
	return rep, nil
}

// reworkFrom computes the report from parsed commits:
//
//   - A commit is reverted when another commit's message names its full ID in
//     a revert trailer (decision E). It counts in every module it touched.
//   - A commit is reworked in module M when a fix commit (isFixCommit) other
//     than a revert of it, authored strictly later and at most days*86400
//     seconds after it, touched one of its files in M (decisions C, D, F).
func reworkFrom(commits []reworkCommit, authorRe *regexp.Regexp, days int) ReworkReport {
	rep := ReworkReport{Author: authorRe.String(), ReworkDays: days, Modules: []ModuleRework{}}
	revertedBy := map[string]map[string]bool{} // reverted ID -> reverting commit IDs
	fixesOf := map[string][]reworkCommit{}     // path -> fix commits that touched it
	for _, c := range commits {
		for _, id := range revertedIDs(c) {
			if revertedBy[id] == nil {
				revertedBy[id] = map[string]bool{}
			}
			revertedBy[id][c.SHA] = true
		}
		if isFixCommit(c.Subject) {
			for _, f := range c.Files {
				fixesOf[f] = append(fixesOf[f], c)
			}
		}
	}
	limit := int64(days) * 86400
	mods := map[string]*ModuleRework{}
	for _, c := range commits {
		if !authorRe.MatchString(c.Author) {
			continue
		}
		reverted := len(revertedBy[c.SHA]) > 0
		reworkedIn := map[string]bool{}
		touched := map[string]bool{}
		for _, f := range c.Files {
			m := topSegment(f)
			touched[m] = true
			for _, fix := range fixesOf[f] {
				if revertedBy[c.SHA][fix.SHA] {
					continue // a revert of c is counted as a revert, not as rework (decision D)
				}
				// d > 0 also leaves out c itself.
				if d := fix.AuthorTS - c.AuthorTS; d > 0 && d <= limit {
					reworkedIn[m] = true
				}
			}
		}
		rep.Total.Commits++
		if reverted {
			rep.Total.Reverted++
		}
		if len(reworkedIn) > 0 {
			rep.Total.Reworked++
		}
		for m := range touched {
			mr := mods[m]
			if mr == nil {
				mr = &ModuleRework{Module: m}
				mods[m] = mr
			}
			mr.Commits++
			if reverted {
				mr.Reverted++
			}
			if reworkedIn[m] {
				mr.Reworked++
			}
		}
	}
	for _, mr := range mods {
		rep.Modules = append(rep.Modules, *mr)
	}
	sort.Slice(rep.Modules, func(i, j int) bool { return rep.Modules[i].Module < rep.Modules[j].Module })
	return rep
}
