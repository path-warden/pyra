// Package evidence builds the pyra.evidence/v1 document that `pyra gate
// --evidence` writes (OKF-GRGF6NN9NVWE Requirement 3). It records what was
// judged, with what inputs, and the result, so that a governance decision can
// be bound to a gate run and replayed from it.
//
// The document is canonical JSON: object keys sorted, no HTML escaping,
// two-space indentation, and a trailing newline. Two runs on identical inputs
// with identical flags give identical bytes (REQ-306), so the document reads no
// clock: the evaluation time is the caller's, or absent (REQ-305).
package evidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"github.com/chasedputnam/pyra/internal/canon/gate"
	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/rulecatalog"
)

// Schema names the document's format.
const Schema = "pyra.evidence/v1"

// Inputs are what one gate run used and produced.
type Inputs struct {
	PyraVersion    string
	BinarySHA256   string
	EvaluationTime string // the caller's --evaluation-time, verbatim, or ""

	ConfigFrom  string // "file", "commit", "worktree", or "default"
	ConfigBytes []byte // nil for the default
	CanonFrom   string // "commit" or "worktree"
	CanonRef    string // the trusted commit, when CanonFrom is "commit"
	CanonSHA256 string // canon.CorpusDigest
	CanonFiles  int

	Risk      bool
	Plan      string                    // the --plan artifact ID, or ""
	Grounding string                    // "plan", "all", or ""
	History   *changerisk.HistoryStatus // when --risk ran

	Subject      changegate.Subject
	ChangedFiles int // -1 when no change source

	Result   gate.Result
	Unparsed []string // changed files that no grammar parses and no analyzer fact describes, sorted (REQ-1204)
}

type document struct {
	Schema             string     `json:"schema"`
	RuleCatalogVersion string     `json:"rule_catalog_version"`
	Pyra               pyraInfo   `json:"pyra"`
	EvaluationTime     string     `json:"evaluation_time,omitempty"`
	Inputs             inputsInfo `json:"inputs"`
	Subject            subject    `json:"subject"`
	Coverage           coverage   `json:"coverage"`
	Result             result     `json:"result"`
	ResultSHA256       string     `json:"result_sha256"`
}

type pyraInfo struct {
	Version      string `json:"version"`
	BinarySHA256 string `json:"binary_sha256"`
}

type inputsInfo struct {
	Config  configInfo   `json:"config"`
	Canon   canonInfo    `json:"canon"`
	History *historyInfo `json:"history,omitempty"`
	Flags   flags        `json:"flags"`
}

type configInfo struct {
	From   string `json:"from"`
	SHA256 string `json:"sha256,omitempty"`
}

type canonInfo struct {
	From      string `json:"from"`
	Ref       string `json:"ref,omitempty"`
	SHA256    string `json:"sha256"`
	Artifacts int    `json:"artifacts"`
}

type historyInfo struct {
	Source  string `json:"source"`
	Shallow bool   `json:"shallow"`
	Partial bool   `json:"partial"`
	Sampled int    `json:"sampled"`
}

type flags struct {
	Risk      bool   `json:"risk"`
	Plan      string `json:"plan,omitempty"`
	Grounding string `json:"grounding,omitempty"`
}

type subject struct {
	Kind         string `json:"kind"`
	Base         string `json:"base,omitempty"`
	Head         string `json:"head,omitempty"`
	DiffSHA256   string `json:"diff_sha256,omitempty"`
	ChangedFiles int    `json:"changed_files"`
}

type coverage struct {
	Unparsed []string `json:"unparsed"`
}

type result struct {
	Passed   bool    `json:"passed"`
	Blocking int     `json:"blocking"`
	Advisory int     `json:"advisory"`
	Issues   []issue `json:"issues"`
}

// issue is a finding as the evidence records it. Severity is the outcome
// under the enforcement policy: "error" blocks, "warning" does not. Facts are
// the typed details; Message is human-readable and can hold repository text,
// so a consumer that records values should read Code and Facts only.
type issue struct {
	Code     string       `json:"code"`
	Severity string       `json:"severity"`
	Path     string       `json:"path,omitempty"`
	Line     int          `json:"line,omitempty"`
	Facts    *model.Facts `json:"facts,omitempty"`
	Message  string       `json:"message"`
}

// Build returns the evidence document for in.
func Build(in Inputs) ([]byte, error) {
	doc := document{
		Schema:             Schema,
		RuleCatalogVersion: rulecatalog.Version,
		Pyra:               pyraInfo{Version: in.PyraVersion, BinarySHA256: in.BinarySHA256},
		EvaluationTime:     in.EvaluationTime,
		Inputs: inputsInfo{
			Config: configInfo{From: in.ConfigFrom},
			Canon:  canonInfo{From: in.CanonFrom, Ref: in.CanonRef, SHA256: in.CanonSHA256, Artifacts: in.CanonFiles},
			Flags:  flags{Risk: in.Risk, Plan: in.Plan, Grounding: in.Grounding},
		},
		Subject: subject{
			Kind: in.Subject.Kind, Base: in.Subject.Base, Head: in.Subject.Head,
			DiffSHA256: in.Subject.DiffSHA256, ChangedFiles: max(in.ChangedFiles, 0),
		},
		Coverage: coverage{Unparsed: nonNil(in.Unparsed)},
		Result:   resultSection(in.Result),
	}
	if in.ConfigBytes != nil {
		doc.Inputs.Config.SHA256 = SHA256(in.ConfigBytes)
	}
	if in.History != nil {
		h := *in.History
		doc.Inputs.History = &historyInfo{Source: h.Source, Shallow: h.Shallow, Partial: h.Partial, Sampled: h.Sampled}
	}
	sum, err := sectionSHA256(doc.Result)
	if err != nil {
		return nil, err
	}
	doc.ResultSHA256 = sum
	return Canonical(doc, true)
}

// ResultSHA256 is the result_sha256 that an evidence document for res holds,
// so a caller that reports only a verdict, such as `pyra require`, binds it to
// the same value (OKF-GRGF6NN9NVWE REQ-307, REQ-1301).
func ResultSHA256(res gate.Result) (string, error) {
	return sectionSHA256(resultSection(res))
}

func resultSection(res gate.Result) result {
	r := result{Passed: res.Passed(), Blocking: res.Blocking, Advisory: res.Advisory, Issues: []issue{}}
	for _, iss := range res.Issues {
		r.Issues = append(r.Issues, issue{
			Code: iss.Code, Severity: iss.Severity, Path: iss.Path, Line: iss.Line, Facts: iss.Facts, Message: iss.Message,
		})
	}
	return r
}

// sectionSHA256 is the SHA-256 of r's compact canonical form, without the
// trailing newline.
func sectionSHA256(r result) (string, error) {
	compact, err := Canonical(r, false)
	if err != nil {
		return "", err
	}
	return SHA256(bytes.TrimSuffix(compact, []byte("\n"))), nil
}

// Canonical encodes v as canonical JSON: object keys sorted, no HTML escaping,
// numbers as written, two-space indentation when indent is set, and a trailing
// newline. result_sha256 is the SHA-256 of the result section's compact form,
// without the newline.
func Canonical(v any, indent bool) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(generic); err != nil { // maps encode with sorted keys
		return nil, err
	}
	return out.Bytes(), nil
}

// SHA256 returns the hex SHA-256 of data.
func SHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// BinarySHA256 returns the hex SHA-256 of the running executable, or "" when it
// cannot be read.
func BinarySHA256() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
