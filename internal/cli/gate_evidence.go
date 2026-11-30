package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/chasedputnam/pyra/internal/canon"
	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/evidence"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/trusted"
)

// checkEvidenceFlags refuses --evaluation-time without --evidence, a time that
// is not RFC 3339, and --evidence with --recursive, whose merged result the
// document's single Canon digest and subject could not describe.
func checkEvidenceFlags(path, evalTime string, recursive bool) error {
	switch {
	case evalTime != "" && path == "":
		return errors.New("--evaluation-time needs --evidence")
	case path != "" && recursive:
		return errors.New("--evidence cannot be combined with --recursive")
	}
	if evalTime != "" {
		if _, err := time.Parse(time.RFC3339, evalTime); err != nil {
			return fmt.Errorf("--evaluation-time %q is not an RFC 3339 time", evalTime)
		}
	}
	return nil
}

// writeEvidence builds the evidence document for one gate run and writes it
// atomically to path, which read-only mode allows because the caller named it
// (OKF-GRGF6NN9NVWE REQ-302, REQ-702).
func writeEvidence(path, evalTime, storeRoot string, inputs trusted.Resolved, src changegate.Source, on, risk bool, checks gateChecks, run gateRun, facts *changerisk.AnalyzerFacts) error {
	subject, err := changegate.DescribeSubject(storeRoot, src, on)
	if err != nil {
		return err
	}
	digest, files, err := canon.CorpusDigest(inputs.CanonRoot, inputs.Config)
	if err != nil {
		return err
	}
	in := evidence.Inputs{
		PyraVersion:    version,
		BinarySHA256:   evidence.BinarySHA256(),
		EvaluationTime: evalTime,
		ConfigFrom:     inputs.ConfigFrom,
		ConfigBytes:    inputs.ConfigBytes,
		CanonFrom:      inputs.CanonFrom,
		CanonRef:       inputs.CanonRef,
		CanonSHA256:    digest,
		CanonFiles:     files,
		Risk:           risk,
		Plan:           checks.Plan.ID,
		Grounding:      checks.Grounding,
		Subject:        subject,
		ChangedFiles:   run.Changed,
		Unparsed:       unparsedFiles(storeRoot, run.Files, facts),
		Result:         run.Result,
	}
	if run.Risk != nil {
		h := run.Risk.History
		in.History = &h
	}
	if in.ConfigFrom == "" {
		in.ConfigFrom = "default"
	}
	data, err := evidence.Build(in)
	if err != nil {
		return err
	}
	tmp := path + ".pyra-tmp"
	statepath.AllowOutput(path)
	statepath.AllowOutput(tmp)
	if err := statepath.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := statepath.Rename(tmp, path); err != nil {
		_ = statepath.Remove(tmp)
		return err
	}
	return nil
}

// unparsedFiles returns, sorted, the changed files that no built-in grammar
// parses and facts does not describe (OKF-GRGF6NN9NVWE REQ-1204). Files in no
// programming language, such as documentation and configuration, are listed
// too. A file is classified as it is in the working tree, as the code graph
// reads it; a file that is not there, such as a deleted one, by its name.
func unparsedFiles(storeRoot string, files []string, facts *changerisk.AnalyzerFacts) []string {
	reg := codeintel.DefaultRegistry()
	var out []string
	for _, f := range files {
		if facts.Covers(f) {
			continue
		}
		if _, parsed := reg.LanguageOfFile(filepath.Join(storeRoot, filepath.FromSlash(f))); parsed {
			continue
		}
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}
