package intelligence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// modeAliases maps accepted query-mode spellings to their canonical mode.
var modeAliases = map[string]string{
	"ask":               "answer",
	"decision_evidence": "why",
	"decisions":         "why",
	"get_dead_code":     "dead_code",
	"files":             "path",
	"symbols":           "symbol",
	"definition":        "symbol",
	"source":            "text",
	"callers":           "blast_radius",
	"provider_cost":     "costs",
	"usage":             "costs",
	"providers":         "status",
	"hybrid":            "search",
	"findings":          "health",
}

var supportedModes = map[string]bool{"search": true, "text": true, "path": true, "symbol": true, "get_symbol": true, "search_codebase": true, "dependency_path": true, "get_dependency_path": true, "execution_flows": true, "get_execution_flows": true, "blast_radius": true, "get_blast_radius": true, "architecture": true, "get_architecture": true, "conformance": true, "get_conformance": true, "health": true, "get_health": true, "dead_code": true, "risk": true, "get_risk": true, "get_change_risk": true, "refactoring": true, "refactoring_proposal": true, "review": true, "generate_refactoring_code": true, "why": true, "get_why": true, "overview": true, "get_overview": true, "answer": true, "get_answer": true, "context": true, "get_context": true, "list_repos": true, "costs": true, "get_costs": true, "status": true, "get_status": true}

// normalizeMode lower-cases a mode, maps "-" to "_", defaults to "search", and
// resolves aliases.
func normalizeMode(mode string) string {
	m := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(mode)), "-", "_")
	if m == "" {
		return "search"
	}
	if alias, ok := modeAliases[m]; ok {
		return alias
	}
	return m
}

// queryAnalyzer serves the analyzer-backed modes from the injected engines. It
// never falls back to snapshot placeholder scoring (OKF-27TJ9XVBF6DY REQ-406).
func (r *RepositoryBackend) queryAnalyzer(ctx context.Context, mode string, req QueryRequest) (QueryResult, error) {
	out := QueryResult{Operation: OperationQuery}
	if r.analyzer == nil {
		return out, NewError("unavailable", OpQuery, ErrUnavailable, "query mode %q requires the analysis engines (analyzer) and none is configured", req.Mode)
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	var data any
	switch mode {
	case "get_change_risk":
		sel := ParseChangeSelector(req.Text)
		if req.Selector != nil {
			sel = *req.Selector
		}
		raw, err := r.analyzer.ChangeRisk(ctx, sel)
		if err != nil {
			return out, analyzerError(mode, err)
		}
		out.Data = raw
		out.Items = changeRiskItems(raw)
	case "risk", "get_risk":
		targets := requestTargets(req)
		risks, err := r.analyzer.TargetRisk(ctx, targets)
		if err != nil {
			return out, analyzerError(mode, err)
		}
		data = risks
		for _, tr := range risks {
			out.Items = append(out.Items, targetRiskItem(tr))
		}
	case "blast_radius", "get_blast_radius":
		target := strings.TrimSpace(req.Text)
		if len(req.Targets) > 0 {
			target = req.Targets[0]
		}
		res, err := r.analyzer.BlastRadius(ctx, BlastRequest{Target: target, Depth: req.Limits.MaxDepth, MinConfidence: req.MinConfidence})
		if err != nil {
			return out, analyzerError(mode, err)
		}
		data = res
		for _, h := range res.Dependents {
			out.Items = append(out.Items, QueryItem{ID: "reach:" + h.ID, Title: h.ID, Summary: fmt.Sprintf("dependent at %d hop(s)", h.Hops), Path: h.File, Symbol: h.Name, Score: 1 / float64(h.Hops)})
		}
	case "dependency_path", "get_dependency_path":
		from, to := req.From, req.To
		if fields := strings.Fields(req.Text); from == "" && to == "" && len(fields) >= 2 {
			from, to = fields[0], fields[1]
		}
		res, err := r.analyzer.DependencyPath(ctx, PathRequest{From: from, To: to, MinConfidence: req.MinConfidence})
		if err != nil {
			return out, analyzerError(mode, err)
		}
		data = res
		for i, id := range res.Path {
			out.Items = append(out.Items, QueryItem{ID: "path:" + id, Title: id, Summary: fmt.Sprintf("dependency path step %d/%d", i+1, len(res.Path)), Symbol: id, Score: 1})
		}
		if !res.Found && res.NearestCommon != "" {
			out.Items = append(out.Items, QueryItem{ID: "nearest_common:" + res.NearestCommon, Title: res.NearestCommon, Summary: "nearest common dependency (no direct path)", Symbol: res.NearestCommon, Score: .5})
		}
	case "execution_flows", "get_execution_flows":
		res, err := r.analyzer.ExecutionFlows(ctx, FlowsRequest{Entries: requestTargets(req), Depth: req.Limits.MaxDepth, MinConfidence: req.MinConfidence})
		if err != nil {
			return out, analyzerError(mode, err)
		}
		data = res
		for _, f := range res.Flows {
			out.Items = append(out.Items, QueryItem{ID: "flow:" + f.Entry, Title: f.Entry, Summary: fmt.Sprintf("%d step(s), ended: %s", len(f.Nodes), f.Termination), Symbol: f.Entry, Score: f.Score})
		}
	}
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return out, NewError("internal", OpQuery, err, "encode %s result", mode)
		}
		out.Data = raw
	}
	revision := gitRevision(r.root)
	for i := range out.Items {
		out.Items[i].Authority = AuthorityInferred
		out.Items[i].Freshness = FreshnessFresh
		out.Items[i].Evidence = []Evidence{{Kind: EvidenceMeasured, Authority: AuthorityInferred, Freshness: FreshnessFresh, Repository: RepositoryIdentity(r.root), Path: out.Items[i].Path, Symbol: out.Items[i].Symbol, Revision: revision}}
	}
	limit := req.Page.Limit
	if limit <= 0 {
		limit = req.Limits.MaxResults
	}
	total := len(out.Items)
	if limit > 0 && total > limit {
		out.Items = out.Items[:limit]
	}
	out.Page = PageInfo{Limit: limit, Returned: len(out.Items), Total: total, HasMore: len(out.Items) < total}
	out.Provenance = Provenance{Source: "live_analysis", Provider: "builtin", Revision: revision, Authority: AuthorityInferred, Freshness: FreshnessFresh}
	return out, ctx.Err()
}

func requestTargets(req QueryRequest) []string {
	if len(req.Targets) > 0 {
		return append([]string(nil), req.Targets...)
	}
	return strings.Fields(req.Text)
}

func analyzerError(mode string, err error) error {
	var ie *Error
	if errors.As(err, &ie) {
		return err
	}
	return NewError("internal", OpQuery, err, "%s: %v", mode, err)
}

func targetRiskItem(tr TargetRisk) QueryItem {
	item := QueryItem{ID: "risk:" + tr.Target, Title: tr.Target, Path: tr.Target}
	if !tr.Resolved || tr.Signals == nil {
		item.Summary = "unresolved: " + tr.UnresolvedReason
		return item
	}
	s := tr.Signals
	item.Summary = fmt.Sprintf("hotspot=%.2f owner=%s bus_factor=%d dependents=%d prior_fixes=%d test_gap=%s", s.Hotspot, s.Owner, s.BusFactor, s.Dependents, s.PriorFixes, s.TestGap)
	item.Score = s.Hotspot
	return item
}

// changeRiskItems projects the change-risk report into items: the headline
// first, then one item per directive in report order.
func changeRiskItems(raw json.RawMessage) []QueryItem {
	var rep struct {
		Score      float64 `json:"score"`
		Priority   string  `json:"priority"`
		Percentile float64 `json:"percentile"`
		RankKnown  bool    `json:"rank_known"`
		Ref        string  `json:"ref"`
		Directives []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			File    string `json:"file"`
		} `json:"directives"`
	}
	if json.Unmarshal(raw, &rep) != nil {
		return nil
	}
	headline := fmt.Sprintf("ranking unavailable — raw %.1f/10 (uncalibrated)", rep.Score)
	if rep.RankKnown {
		headline = fmt.Sprintf("%s (%.0fth pct of this repo) — raw %.1f/10 (uncalibrated)", rep.Priority, rep.Percentile, rep.Score)
	}
	items := []QueryItem{{ID: "change-risk:" + rep.Ref, Title: "Change risk (" + rep.Ref + ")", Summary: headline, Score: rep.Score}}
	for i, d := range rep.Directives {
		items = append(items, QueryItem{ID: fmt.Sprintf("directive:%03d:%s", i, d.Code), Title: d.Code, Summary: d.Message, Path: d.File})
	}
	return items
}
