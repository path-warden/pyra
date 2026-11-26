package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/testkit"
	"github.com/chasedputnam/pyra/internal/tokens"
	mcpapi "github.com/mark3labs/mcp-go/mcp"
)

// pagedRepo serves n items and an n-entry data list, honouring Page.Limit for
// items only (as the analyzer-backed modes do).
type pagedRepo struct{ n int }

func (r pagedRepo) Refresh(context.Context, intelligence.RefreshRequest) (intelligence.RefreshResult, error) {
	return intelligence.RefreshResult{}, nil
}
func (r pagedRepo) Mutate(context.Context, intelligence.MutateRequest) (intelligence.MutateResult, error) {
	return intelligence.MutateResult{}, nil
}
func (r pagedRepo) Status(context.Context, intelligence.StatusRequest) (intelligence.StatusResult, error) {
	return intelligence.StatusResult{}, nil
}
func (r pagedRepo) Query(_ context.Context, req intelligence.QueryRequest) (intelligence.QueryResult, error) {
	var out intelligence.QueryResult
	var deps []map[string]any
	for i := 0; i < r.n; i++ {
		id := fmt.Sprintf("dep-%03d", i)
		out.Items = append(out.Items, intelligence.QueryItem{ID: id, Summary: strings.Repeat("s", 60)})
		deps = append(deps, map[string]any{"id": id, "file": "pkg/" + id + ".go", "hops": 1})
	}
	limit := req.Page.Limit
	if limit <= 0 {
		limit = req.Limits.MaxResults
	}
	total := len(out.Items)
	if limit > 0 && limit < total {
		out.Items = out.Items[:limit]
	}
	out.Page = intelligence.PageInfo{Limit: limit, Returned: len(out.Items), Total: total, HasMore: len(out.Items) < total}
	out.Data, _ = json.Marshal(map[string]any{"target": "x", "dependents": deps})
	return out, nil
}

var pagedSpec = intelligence.ToolSpec{
	Name: "paged", Mode: "get_blast_radius", Primary: "target", Basis: intelligence.BasisLiveGraph,
	ShedOrder: []string{"data.dependents", "items"},
	Params: []intelligence.ToolParam{
		{Name: "target", Type: intelligence.ParamString},
		{Name: "limit", Type: intelligence.ParamNumber},
		{Name: "offset", Type: intelligence.ParamNumber},
	},
}

func charEstimate(s string) int { return (len(s) + 3) / 4 }

type decoded struct {
	Result struct {
		Items []intelligence.QueryItem `json:"items"`
		Data  struct {
			Dependents []struct {
				ID string `json:"id"`
			} `json:"dependents"`
		} `json:"data"`
	} `json:"result"`
	Meta struct {
		Omitted []Omission `json:"omitted"`
	} `json:"_meta"`
}

func callBudgeted(t *testing.T, repo intelligence.Repository, args map[string]any, budget int) (string, decoded) {
	t.Helper()
	env, err := intelligence.CallTool(context.Background(), repo, t.TempDir(), pagedSpec, args)
	if err != nil {
		t.Fatal(err)
	}
	text, err := budgetEnvelope(env, pagedSpec, args, budget, charEstimate)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("budgeted result is not valid JSON:\n%s", text)
	}
	var d decoded
	if err := json.Unmarshal([]byte(text), &d); err != nil {
		t.Fatal(err)
	}
	return text, d
}

// TestShedOrderAndRetryRetrievesRemoved proves lists shed in declared order and
// that following each omission's retry arguments (advancing offset by limit)
// retrieves exactly the removed entries (OKF-6XT62SP2VB99 REQ-401, REQ-403).
func TestShedOrderAndRetryRetrievesRemoved(t *testing.T) {
	testkit.WithNoNetwork(t)
	repo := pagedRepo{n: 60}
	const budget = 1500
	args := map[string]any{"target": "x", "limit": float64(40)}
	text, d := callBudgeted(t, repo, args, budget)
	if charEstimate(text) > budget {
		t.Fatalf("result exceeds budget: %d tokens", charEstimate(text))
	}
	if len(d.Meta.Omitted) == 0 || d.Meta.Omitted[0].Class != "data.dependents" {
		t.Fatalf("data.dependents must shed first: %+v", d.Meta.Omitted)
	}
	have := map[string][]string{}
	for _, it := range d.Result.Items {
		have["items"] = append(have["items"], it.ID)
	}
	for _, dep := range d.Result.Data.Dependents {
		have["data.dependents"] = append(have["data.dependents"], dep.ID)
	}
	full := map[string]int{"items": 40, "data.dependents": 60}
	for _, o := range d.Meta.Omitted {
		if o.Retry == nil {
			t.Fatalf("list omission %s has no retry arguments", o.Class)
		}
		if o.Retry["target"] != "x" {
			t.Errorf("retry must keep the original arguments: %v", o.Retry)
		}
		got := 0
		retry := o.Retry
		for got < o.Count {
			rtext, rd := callBudgeted(t, repo, retry, budget)
			if charEstimate(rtext) > budget {
				t.Errorf("retry response exceeds the budget (%d tokens)", charEstimate(rtext))
			}
			if retry["shed_class"] != o.Class {
				t.Fatalf("retry must name its class: %v", retry)
			}
			// A data-list retry pages only that list; items stay at their
			// first window.
			if o.Class != "items" && len(rd.Result.Items) > 0 && rd.Result.Items[0].ID != "dep-000" {
				t.Errorf("a %s retry shifted items to %s", o.Class, rd.Result.Items[0].ID)
			}
			var ids []string
			if o.Class == "items" {
				for _, it := range rd.Result.Items {
					ids = append(ids, it.ID)
				}
			} else {
				for _, dep := range rd.Result.Data.Dependents {
					ids = append(ids, dep.ID)
				}
			}
			// A retried page may itself be shed; follow its own retry.
			for _, ro := range rd.Meta.Omitted {
				if ro.Class == o.Class {
					t.Fatalf("retry page was shed again (chunk too large): %+v", ro)
				}
			}
			if len(ids) == 0 {
				t.Fatalf("retry %v made no progress", retry)
			}
			have[o.Class] = append(have[o.Class], ids...)
			got += len(ids)
			next := map[string]any{}
			for k, v := range retry {
				next[k] = v
			}
			next["offset"] = float64(toInt(retry["offset"]) + toInt(retry["limit"]))
			if rem := o.Count - got; rem < toInt(retry["limit"]) {
				next["limit"] = float64(rem)
			}
			retry = next
		}
	}
	for class, n := range full {
		ids := have[class]
		if len(ids) != n {
			t.Fatalf("%s: retrieved %d of %d", class, len(ids), n)
		}
		for i, id := range ids {
			if id != fmt.Sprintf("dep-%03d", i) {
				t.Fatalf("%s[%d] = %s: retries must retrieve the removed entries in order", class, i, id)
			}
		}
	}
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// TestShedElidesOversizedItem proves one remaining oversized item has its
// longest string fields elided and recorded (REQ-404).
func TestShedElidesOversizedItem(t *testing.T) {
	env := map[string]any{
		"result": map[string]any{"items": []any{map[string]any{"id": "a", "summary": strings.Repeat("x", 5000), "title": "short"}}},
		"_meta":  map[string]any{"stale": false},
	}
	out, omitted := Shed(env, []string{"items"}, 200, charEstimate, retryArgs(map[string]any{}))
	text := marshalIndent(out)
	if !json.Valid([]byte(text)) || charEstimate(text) > 200 {
		t.Fatalf("elided result must be valid and fit: %d tokens\n%s", charEstimate(text), text)
	}
	if !strings.Contains(text, `"[elided 5000 chars]"`) || !strings.Contains(text, `"title": "short"`) {
		t.Errorf("expected only the long field elided:\n%s", text)
	}
	var classes []string
	for _, o := range omitted {
		classes = append(classes, o.Class)
	}
	if strings.Join(classes, ",") != "field:summary" {
		t.Errorf("omissions = %+v", omitted)
	}
}

// TestShedPropertyValidJSON fuzzes oversized envelopes: every budgeted result
// is valid JSON with its envelope intact (REQ-402).
func TestShedPropertyValidJSON(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var gen func(depth int) any
	gen = func(depth int) any {
		switch k := rng.Intn(6); {
		case depth > 3 || k == 0:
			return strings.Repeat(string(rune('a'+rng.Intn(26))), rng.Intn(400)) + "\"\\\n\u2028<>&"
		case k == 1:
			return json.Number(fmt.Sprint(rng.Float64()))
		case k == 2:
			return rng.Intn(2) == 0
		case k == 3:
			var l []any
			for i := rng.Intn(12); i > 0; i-- {
				l = append(l, gen(depth+1))
			}
			return l
		default:
			m := map[string]any{}
			for i := rng.Intn(5); i > 0; i-- {
				m[fmt.Sprintf("k%d", rng.Intn(9))] = gen(depth + 1)
			}
			return m
		}
	}
	for i := 0; i < 300; i++ {
		var items []any
		for j := rng.Intn(30); j > 0; j-- {
			items = append(items, gen(1))
		}
		data := map[string]any{"list": []any{gen(1), gen(1), gen(1)}, "x": gen(1)}
		env := map[string]any{"result": map[string]any{"items": items, "data": data, "page": map[string]any{"returned": len(items)}}, "_meta": map[string]any{}}
		budget := 20 + rng.Intn(2000)
		out, _ := Shed(env, []string{"data.list", "items", "missing.path"}, budget, charEstimate, retryArgs(map[string]any{"q": "x"}))
		text := marshalIndent(out)
		if !json.Valid([]byte(text)) {
			t.Fatalf("case %d: invalid JSON", i)
		}
		var back map[string]any
		_ = json.Unmarshal([]byte(text), &back)
		if back["result"] == nil || back["_meta"] == nil {
			t.Fatalf("case %d: envelope lost: %s", i, text)
		}
	}
}

// TestBudgetFitsUnchanged proves a result within budget is returned exactly
// as before (no _meta.omitted).
func TestBudgetFitsUnchanged(t *testing.T) {
	env, err := intelligence.CallTool(context.Background(), pagedRepo{n: 2}, t.TempDir(), pagedSpec, map[string]any{"target": "x"})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(env, "", "  ")
	got, err := budgetEnvelope(env, pagedSpec, nil, 1<<20, charEstimate)
	if err != nil || got != string(want) {
		t.Fatalf("within-budget result changed (%v):\n%s", err, got)
	}
}

// TestBudgetSharedOfflineEstimator proves budgeting measures with the token
// estimator package used by compression_stats, offline (REQ-405, REQ-705),
// and that legacy tools keep character truncation (REQ-406).
func TestBudgetSharedOfflineEstimator(t *testing.T) {
	testkit.WithNoNetwork(t)
	t.Setenv("TIKTOKEN_CACHE_DIR", t.TempDir()) // nothing cached: must not download
	s, _ := metaServer(t)
	if s.estimator == nil {
		t.Fatal("server has no estimator")
	}
	if got := s.estimator.Count(strings.Repeat("a", 400)); got != 100 {
		t.Errorf("uncached offline estimator should use the 4 chars/token fallback, got %d", got)
	}
	if got := budgetTokens(400, strings.Repeat("a", 800), s.estimator.Count); got != 400/tokens.FallbackRatio {
		t.Errorf("fallback budget tokens = %d", got)
	}
	s.maxResultChars = 400
	res, err := s.jsonResult(map[string]string{"body": strings.Repeat("z", 1000)})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Content[0].(mcpapi.TextContent).Text; !strings.HasSuffix(text, "...truncated") || len(text) != 400+len("\n...truncated") {
		t.Errorf("legacy results keep character truncation, got %d chars", len(text))
	}
}

// TestShedManySmallFieldsFitsQuickly covers the worst case the elision loop
// used to hit: one item with thousands of medium strings. Shedding must stay
// fast and still fit, falling back to trimming the nested list.
func TestShedManySmallFieldsFitsQuickly(t *testing.T) {
	var ev []any
	for i := 0; i < 2000; i++ {
		ev = append(ev, map[string]any{"quote": strings.Repeat(fmt.Sprint(i%10), 65), "path": "a.go"})
	}
	var tags []any
	for i := 0; i < 500; i++ {
		tags = append(tags, fmt.Sprintf("t%03d", i))
	}
	for name, item := range map[string]map[string]any{"evidence": {"id": "a", "evidence": ev}, "tags": {"id": "b", "tags": tags}} {
		env := map[string]any{"result": map[string]any{"items": []any{item}}, "_meta": map[string]any{}}
		started := time.Now()
		out, omitted := Shed(env, []string{"items"}, 300, charEstimate, retryArgs(map[string]any{}))
		if d := time.Since(started); d > 5*time.Second {
			t.Errorf("%s: shedding took %s", name, d)
		}
		text := marshalIndent(out)
		if !json.Valid([]byte(text)) || charEstimate(text) > 300 {
			t.Errorf("%s: result must be valid and fit: %d tokens", name, charEstimate(text))
		}
		found := false
		for _, o := range omitted {
			if strings.HasPrefix(o.Class, "list:items[0].") && o.Count > 0 {
				found = true
			}
			if o.Count == 0 {
				t.Errorf("%s: zero-count omission %+v", name, o)
			}
		}
		if !found {
			t.Errorf("%s: expected a list: omission, got %+v", name, omitted)
		}
	}
}

// TestBudgetIndependentOfTokenizer proves the shed point is the same number
// of characters whether the estimator is the 4-chars/token fallback or a
// denser tokenizer, so output does not depend on the tiktoken cache.
func TestBudgetIndependentOfTokenizer(t *testing.T) {
	dense := func(s string) int { return (len(s) + 2) / 3 }
	var kept []int
	for _, est := range []func(string) int{charEstimate, dense} {
		env, err := intelligence.CallTool(context.Background(), pagedRepo{n: 60}, t.TempDir(), pagedSpec, map[string]any{"target": "x", "limit": float64(40)})
		if err != nil {
			t.Fatal(err)
		}
		text, err := budgetEnvelopeChars(env, pagedSpec, nil, 6000, est)
		if err != nil {
			t.Fatal(err)
		}
		var d decoded
		_ = json.Unmarshal([]byte(text), &d)
		if len(d.Meta.Omitted) == 0 {
			t.Fatal("the fixture must exceed the budget")
		}
		kept = append(kept, len(d.Result.Items)*1000+len(d.Result.Data.Dependents))
		if len(text) > 6600 {
			t.Errorf("result is %d characters for a 6000-character budget", len(text))
		}
	}
	if kept[0] != kept[1] {
		t.Errorf("shedding differs by tokenizer: %v", kept)
	}
}
