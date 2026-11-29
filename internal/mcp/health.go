package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/chasedputnam/pyra/internal/codehealth"
	"github.com/chasedputnam/pyra/internal/healthsession"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/refactor"
	"github.com/chasedputnam/pyra/internal/triage"
)

// healthSessionLocked returns the shared code-health session (the same
// inputs `pyra health` uses), rebuilding it when the repository state or the
// triage file changed since it was built. The caller holds s.healthMu.
func (s *Server) healthSessionLocked() *healthsession.Session {
	key := healthsession.StateKey(s.bundleDir)
	if s.session != nil && key == s.sessionKey {
		return s.session
	}
	if s.session != nil {
		s.session.Close()
		s.session = nil
	}
	s.health = nil
	sess, err := healthsession.New(s.bundleDir, healthsession.Options{Ops: s.code, Store: s.store})
	if err != nil {
		return nil
	}
	s.session, s.sessionKey = sess, key
	return s.session
}

// healthReport lazily builds and caches the default code-health report.
func (s *Server) healthReport() *codehealth.Report {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	sess := s.healthSessionLocked()
	if sess == nil {
		return nil
	}
	if s.health == nil {
		sess.In.ShowExpected, sess.In.IncludeTriaged = false, false
		if rep, err := sess.Analyze(); err == nil {
			s.health = &rep
		}
	}
	return s.health
}

// healthWith analyzes with explicit listing options and, when plans is set,
// returns the ranked plans computed exactly as `pyra health
// --refactoring-targets` does (OKF-GZQ0FA2VP32F REQ-205).
func (s *Server) healthWith(showExpected, includeTriaged, plans bool) (*codehealth.Report, []refactor.Plan) {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	sess := s.healthSessionLocked()
	if sess == nil {
		return nil, nil
	}
	sess.In.ShowExpected, sess.In.IncludeTriaged = showExpected, includeTriaged
	rep, err := sess.Analyze()
	sess.In.ShowExpected, sess.In.IncludeTriaged = false, false
	if err != nil {
		return nil, nil
	}
	if !plans {
		return &rep, nil
	}
	return &rep, refactor.Plans(rep, sess.RefactorInputs())
}

func (s *Server) registerHealthTools() {
	s.mcpServer.AddTool(mcp.NewTool("get_health",
		mcp.WithDescription("Score files for code health across three signals (defect / maintainability / performance) from deterministic biomarkers, including loop-scoped performance findings with actionability and magnitude labels. Returns repo KPIs and the lowest-scoring files with their top marker and refactoring suggestion. With include:[\"plans\"], also the ranked refactoring plans of `pyra health --refactoring-targets`. Deterministic and offline."),
		mcp.WithNumber("limit", mcp.Description("Maximum lowest-scoring files (and plans) to return (default 15)")),
		mcp.WithArray("include", mcp.Description("Extra sections: plans (ranked refactoring plans), expected (performance findings labelled expected), triaged (findings hidden by triage)"), mcp.WithStringItems()),
	), s.handleGetHealth)

	// set_finding_status writes triage state, so it is opt-in: the tool
	// surface removes it unless mcp.tools.add names it (REQ-406;
	// OKF-6XT62SP2VB99 REQ-505, REQ-506).
	s.mcpServer.AddTool(mcp.NewTool("set_finding_status",
		mcp.WithDescription("Record a code-health finding as false_positive, acknowledged, or resolved, by the fingerprint get_health reports. Writes .pyra/intelligence/triage.json only; never Canon, and pyra gate never reads it."),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithString("fingerprint", mcp.Required(), mcp.Description("Finding fingerprint from get_health")),
		mcp.WithString("status", mcp.Required(), mcp.Description("false_positive, acknowledged, or resolved")),
		mcp.WithString("reason", mcp.Required(), mcp.Description("Why")),
	), s.handleSetFindingStatus)
}

func stringArgs(args map[string]any, key string) map[string]bool {
	out := map[string]bool{}
	switch v := args[key].(type) {
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok {
				out[strings.TrimSpace(s)] = true
			}
		}
	case string:
		for _, s := range strings.Split(v, ",") {
			out[strings.TrimSpace(s)] = true
		}
	}
	return out
}

func (s *Server) handleGetHealth(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, _ := r.Params.Arguments.(map[string]any)
	include := stringArgs(args, "include")
	delete(include, "")
	for v := range include {
		switch v {
		case "plans", "expected", "triaged":
		default:
			return mcp.NewToolResultError(fmt.Sprintf("unknown include value %q (want plans, expected, or triaged)", v)), nil
		}
	}
	if refused := s.refuseOldIndex(ctx); refused != nil {
		return refused, nil
	}
	if s.repository != nil && len(include) == 0 {
		result, err := s.repository.Query(ctx, intelligence.QueryRequest{Operation: intelligence.OperationQuery, Mode: "get_health", Limits: intelligence.Limits{MaxResults: 20}})
		if err != nil {
			return nil, err
		}
		return s.indexResult(ctx, result)
	}
	var rep *codehealth.Report
	var plans []refactor.Plan
	if len(include) == 0 {
		rep = s.healthReport()
	} else {
		rep, plans = s.healthWith(include["expected"], include["triaged"], include["plans"])
	}
	if rep == nil {
		return s.jsonResult(map[string]any{"available": false, "reason": "no code to analyze"})
	}
	limit := int(getArgFloat(args, "limit"))
	if _, ok := args["limit"]; !ok {
		limit = 15
	}
	var lowest []codehealth.FileHealth
	for _, f := range rep.Files {
		if f.Defect >= 10.0 && f.Performance >= 10.0 {
			continue
		}
		if limit > 0 && len(lowest) >= limit {
			break
		}
		lowest = append(lowest, f)
	}
	out := map[string]any{
		"available":               true,
		"average_health":          rep.AverageHealth,
		"hotspot_health":          rep.HotspotHealth,
		"file_count":              rep.FileCount,
		"worst":                   rep.Worst,
		"lowest":                  lowest,
		"contradictory_decisions": rep.Contradictions,
		"expected_hidden":         rep.ExpectedHidden,
		"triaged_hidden":          rep.TriagedHidden,
	}
	if rep.TriageWarning != "" {
		out["triage_warning"] = rep.TriageWarning
	}
	if include["plans"] {
		out["plans"] = healthsession.Limit(plans, limit)
	}
	return s.jsonResult(out)
}

func (s *Server) handleSetFindingStatus(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, _ := r.Params.Arguments.(map[string]any)
	status, err := triage.ParseStatus(getArgString(args, "status"))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	sess := s.healthSessionLocked()
	if sess == nil {
		return mcp.NewToolResultError("code health is unavailable for this store"), nil
	}
	sess.Reload()
	if sess.Warning != "" {
		return mcp.NewToolResultError(sess.Warning), nil
	}
	sess.In.ShowExpected, sess.In.IncludeTriaged = true, true
	rep, err := sess.Analyze()
	sess.In.ShowExpected, sess.In.IncludeTriaged = false, false
	if err != nil {
		return nil, err
	}
	entry, err := triage.Record(sess.Triage, s.bundleDir, rep, strings.TrimSpace(getArgString(args, "fingerprint")), status, getArgString(args, "reason"), time.Now())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	s.health = nil    // the next get_health reflects the new state
	s.sessionKey = "" // and rebuilds against the new triage file
	return s.jsonResult(map[string]any{"recorded": true, "fingerprint": strings.TrimSpace(getArgString(args, "fingerprint")), "entry": entry, "path": sess.Triage.Path()})
}

// handleRefactoringPatch serves generate_refactoring_code{plan_id}: the
// verified diff for a mechanical plan or an unused-symbol deletion
// (`proposal:<symbol-id>`), otherwise the plan steps with patch_available
// false and a reason (OKF-GZQ0FA2VP32F REQ-301–REQ-304).
func (s *Server) handleRefactoringPatch(spec intelligence.ToolSpec, args map[string]any, planID string) (*mcp.CallToolResult, error) {
	started := time.Now()
	s.healthMu.Lock()
	sess := s.healthSessionLocked()
	var res refactor.PatchResult
	var plan *refactor.Plan
	switch {
	case sess == nil:
		res = refactor.PatchResult{PlanID: planID, Reason: "code health is unavailable for this store"}
	case strings.HasPrefix(planID, "proposal:"):
		res = refactor.DeletePatch(sess.RefactorInputs(), strings.TrimPrefix(planID, "proposal:"))
	default:
		sess.In.ShowExpected, sess.In.IncludeTriaged = false, false
		plans, _, err := sess.Plans()
		if err != nil {
			s.healthMu.Unlock()
			return nil, err
		}
		if p, ok := refactor.FindPlan(plans, planID); ok {
			plan = &p
			res = refactor.Patch(sess.RefactorInputs(), p)
		} else {
			res = refactor.PatchResult{PlanID: planID, Reason: "unknown plan id (list plans with get_health include:[\"plans\"])"}
		}
	}
	s.healthMu.Unlock()

	summary := res.Diff
	if !res.PatchAvailable {
		summary = "patch_available: false: " + res.Reason
	}
	title := planID
	if plan != nil {
		title = plan.Type + " " + plan.File
	}
	data, _ := json.Marshal(map[string]any{"patch": res, "plan": plan})
	meta := intelligence.ToolMeta{EvidenceBasis: intelligence.BasisLiveGraph}
	if s.contextManifest {
		src, err := s.patchSources(planID, plan)
		if err != nil {
			return nil, err
		}
		meta.Sources = src
	}
	meta.TimingMS = time.Since(started).Milliseconds()
	env := intelligence.ToolEnvelope{
		Result: intelligence.QueryResult{
			Operation: intelligence.OperationQuery,
			Items:     []intelligence.QueryItem{{ID: planID, Title: title, Summary: summary, Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh}},
			Data:      data,
			Page:      intelligence.PageInfo{Returned: 1, Total: 1},
		},
		Meta: meta,
	}
	return s.budgetResult(spec, args, env)
}
