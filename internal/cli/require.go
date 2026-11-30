package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"

	"github.com/spf13/cobra"

	"github.com/chasedputnam/pyra/internal/canon/gate"
	"github.com/chasedputnam/pyra/internal/canon/model"
	"github.com/chasedputnam/pyra/internal/changegate"
	"github.com/chasedputnam/pyra/internal/changerisk"
	"github.com/chasedputnam/pyra/internal/evidence"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/strictjson"
	"github.com/chasedputnam/pyra/internal/trusted"
)

// RequireSchema is the schema of a `pyra require` payload.
const RequireSchema = "pyra.require/v1"

// maxPayloadBytes bounds a payload. A test lowers it.
var maxPayloadBytes int64 = 1 << 20

var requireCmd = &cobra.Command{
	Use:   "require --payload FILE",
	Short: "Judge one change for a publisher: run the gate read-only on the inputs a payload names and print a verdict",
	Long: `Read a pyra.require/v1 payload, run the gate on its commit range in read-only
mode with the configuration, Canon commit, plan, and change risk it names, and
print one line of JSON: {"blocking": [codes], "pass": bool, "result_sha256": hex}.

Exit status 0 means the change passed and 1 that it is blocked. Status 2 means
there is no verdict: the payload is invalid, an input could not be read, or the
gate could not evaluate the change. Nothing is printed on standard output then.`,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, _ []string) error {
		err := runRequire(cmd)
		var exit *ExitError
		switch {
		case err == nil:
			return nil
		case errors.As(err, &exit) && exit.Code == 1, errors.Is(err, errRequireLeftovers):
			return err // the verdict, or Execute's report of the leftovers, says it
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		return &ExitError{Code: 2, Err: err}
	},
}

func init() {
	rootCmd.AddCommand(requireCmd)
	requireCmd.Flags().String("payload", "", "The pyra.require/v1 payload file (required)")
}

// requirePayload is a pyra.require/v1 document. The pointer fields are
// optional; when present they must not be empty.
type requirePayload struct {
	Schema      string       `json:"schema"`
	Repo        string       `json:"repo"`
	Base        string       `json:"base"`
	Head        string       `json:"head"`
	CanonRef    string       `json:"canon_ref"`
	Config      *string      `json:"config"`
	Plan        *requirePlan `json:"plan"`
	Risk        bool         `json:"risk"`
	HistoryRepo *string      `json:"history_repo"`
}

type requirePlan struct {
	ID     string  `json:"id"`
	SHA256 *string `json:"sha256"`
}

var requireShape = &strictjson.Shape{Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{
	"schema":    {Kind: strictjson.String},
	"repo":      {Kind: strictjson.String},
	"base":      {Kind: strictjson.String},
	"head":      {Kind: strictjson.String},
	"canon_ref": {Kind: strictjson.String},
	"config":    {Kind: strictjson.String},
	"plan": {Kind: strictjson.Object, Fields: map[string]*strictjson.Shape{
		"id":     {Kind: strictjson.String},
		"sha256": {Kind: strictjson.String},
	}, Required: []string{"id"}},
	"risk":         {Kind: strictjson.Bool},
	"history_repo": {Kind: strictjson.String},
}, Required: []string{"schema", "repo", "base", "head", "canon_ref"}}

// objectID is a full SHA-1 or SHA-256 git object ID. A branch or tag name is
// refused, because it can move between the run that produced a change and the
// check that publishes it.
var objectID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// parseRequirePayload validates data against pyra.require/v1 (REQ-1304).
func parseRequirePayload(data []byte) (requirePayload, error) {
	var p requirePayload
	if err := strictjson.Decode(data, requireShape, "payload", &p); err != nil {
		return requirePayload{}, err
	}
	if p.Schema != RequireSchema {
		return requirePayload{}, fmt.Errorf("schema is %q, want %q", p.Schema, RequireSchema)
	}
	if p.Repo == "" {
		return requirePayload{}, errors.New("repo is empty")
	}
	for _, f := range []struct{ name, value string }{{"base", p.Base}, {"head", p.Head}, {"canon_ref", p.CanonRef}} {
		if !objectID.MatchString(f.value) {
			return requirePayload{}, fmt.Errorf("%s %q is not a full commit ID (40 or 64 lowercase hex digits)", f.name, f.value)
		}
	}
	switch {
	case p.Config != nil && *p.Config == "":
		return requirePayload{}, errors.New("config is empty")
	case p.Plan != nil && p.Plan.ID == "":
		return requirePayload{}, errors.New("plan.id is empty")
	case p.Plan != nil && p.Plan.SHA256 != nil && *p.Plan.SHA256 == "":
		return requirePayload{}, errors.New("plan.sha256 is empty")
	case p.HistoryRepo != nil && *p.HistoryRepo == "":
		return requirePayload{}, errors.New("history_repo is empty")
	case p.HistoryRepo != nil && !p.Risk:
		return requirePayload{}, errors.New("history_repo needs risk")
	}
	return p, nil
}

func loadRequirePayload(file string) (requirePayload, error) {
	fh, err := os.Open(file)
	if err != nil {
		return requirePayload{}, err
	}
	defer func() { _ = fh.Close() }()
	data, err := io.ReadAll(io.LimitReader(fh, maxPayloadBytes+1))
	if err != nil {
		return requirePayload{}, err
	}
	if int64(len(data)) > maxPayloadBytes {
		return requirePayload{}, fmt.Errorf("%s: larger than %d bytes", file, maxPayloadBytes)
	}
	p, err := parseRequirePayload(data)
	if err != nil {
		return requirePayload{}, fmt.Errorf("%s: %w", file, err)
	}
	return p, nil
}

// requireVerdict is what `pyra require` prints (REQ-1301).
type requireVerdict struct {
	Pass         bool     `json:"pass"`
	Blocking     []string `json:"blocking"`
	ResultSHA256 string   `json:"result_sha256"`
}

// verdictOf reduces a gate result to its verdict: whether it passed, each
// distinct blocking code once, sorted, and the result_sha256 that the gate's
// evidence document would hold for the same result.
func verdictOf(res gate.Result) (requireVerdict, error) {
	sum, err := evidence.ResultSHA256(res)
	if err != nil {
		return requireVerdict{}, err
	}
	v := requireVerdict{Pass: res.Passed(), Blocking: []string{}, ResultSHA256: sum}
	seen := map[string]bool{}
	for _, iss := range res.Issues {
		if iss.Severity == model.SeverityError && !seen[iss.Code] {
			seen[iss.Code] = true
			v.Blocking = append(v.Blocking, iss.Code)
		}
	}
	sort.Strings(v.Blocking)
	return v, nil
}

var errRequireLeftovers = errors.New("temporary paths were not removed")

// leftoverCheck is leftoverSince. A test replaces it, because no input makes a
// correct run leave a temporary path.
var leftoverCheck = leftoverSince

// leftoverSince reports whether this run left a temporary path that was not
// already left when it started. Execute reports every leftover by name.
func leftoverSince(before []string) bool {
	for _, p := range statepath.Leftovers() {
		if !slices.Contains(before, p) {
			return true
		}
	}
	return false
}

// runRequire returns nil on a pass, an *ExitError with code 1 after printing a
// failing verdict, and any other error when there is no verdict.
func runRequire(cmd *cobra.Command) error {
	statepath.SetReadOnly(true) // whatever --read-only says (REQ-1301)
	before := statepath.Leftovers()
	file, _ := cmd.Flags().GetString("payload")
	if file == "" {
		return errors.New("--payload is required")
	}
	p, err := loadRequirePayload(file)
	if err != nil {
		return fmt.Errorf("--payload: %w", err)
	}
	src := trusted.Source{CanonRef: p.CanonRef}
	if p.Config != nil {
		src.ConfigFile = *p.Config
	}
	inputs, err := trusted.Resolve(p.Repo, src)
	if err != nil {
		return err
	}
	defer func() { _ = inputs.Cleanup() }()
	var checks gateChecks
	if p.Plan != nil {
		checks.Plan.ID = p.Plan.ID
		if p.Plan.SHA256 != nil {
			checks.Plan.SHA256 = *p.Plan.SHA256
		}
		checks.Grounding = changegate.GroundingPlan // as gate --plan does (REQ-901)
	}
	var riskOpts changerisk.Options
	if p.HistoryRepo != nil {
		riskOpts.HistoryRepo = *p.HistoryRepo
	}
	change := changegate.Source{Kind: changegate.SourceRange, Base: p.Base, Head: p.Head}
	run, err := computeGateRun(p.Repo, inputs, change, true, p.Risk, riskOpts, checks)
	if err != nil {
		return err
	}
	v, err := verdictOf(run.Result)
	if err != nil {
		return err
	}
	// The verdict is printed only once nothing can turn it into an error.
	if err := inputs.Cleanup(); err != nil {
		return err
	}
	if leftoverCheck(before) {
		return errRequireLeftovers
	}
	line, err := evidence.Canonical(v, false)
	if err != nil {
		return err
	}
	if _, err := cmd.OutOrStdout().Write(line); err != nil {
		return err
	}
	if !v.Pass {
		return &ExitError{Code: 1, Err: errors.New("the change is blocked")}
	}
	return nil
}
