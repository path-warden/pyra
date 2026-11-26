package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func postJSON(t *testing.T, client *http.Client, url, body string) []byte {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d: %s", url, resp.StatusCode, data)
	}
	return data
}

// OKF-7A7VSFGH6Q3B: the TypeScript client and VS Code extension consume HTTP
// /v1/, which keeps its QueryResult shape; the {result,_meta} envelope is MCP only.
func TestHTTPV1QueryShapeUnchanged(t *testing.T) {
	ts, repo := newTestHTTPServer(t, Config{AuthToken: "secret"})
	defer ts.Close()
	repo.query = func(context.Context, intelligence.QueryRequest) (intelligence.QueryResult, error) {
		return intelligence.QueryResult{Operation: intelligence.OperationQuery, Items: []intelligence.QueryItem{{ID: "x", Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh}}, Provenance: intelligence.Provenance{Authority: intelligence.AuthorityInferred, Freshness: intelligence.FreshnessFresh}}, nil
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(postJSON(t, ts.Client(), ts.URL+"/v1/query", `{"mode":"search","text":"x"}`), &body); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if got := strings.Join(keys, ","); got != "items,operation,page,provenance" {
		t.Fatalf("/v1/query keys = %s, want items,operation,page,provenance", got)
	}
}

// OKF-27TJ9XVBF6DY REQ-401–REQ-404 on the HTTP MCP transport.
func TestHTTPMCPTypedSchemasAndEnvelope(t *testing.T) {
	ts, repo := newTestHTTPServer(t, Config{AuthToken: "secret"})
	defer ts.Close()

	var listed struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Properties map[string]map[string]any `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(postJSON(t, ts.Client(), ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &listed); err != nil {
		t.Fatal(err)
	}
	props := map[string]map[string]map[string]any{}
	for _, tool := range listed.Result.Tools {
		props[tool.Name] = tool.InputSchema.Properties
	}
	for _, spec := range intelligence.ToolSpecs() {
		for _, p := range spec.Params {
			if props[spec.Name][p.Name]["type"] != p.Type {
				t.Errorf("HTTP %s.%s = %v, want type %s", spec.Name, p.Name, props[spec.Name][p.Name], p.Type)
			}
		}
	}

	raw := postJSON(t, ts.Client(), ts.URL+"/mcp", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_risk","arguments":{"targets":["a.go","b.go"],"extra":true}}}`)
	if got := repo.seen.Targets; len(got) != 2 || got[0] != "a.go" || repo.seen.Mode != "get_risk" {
		t.Fatalf("typed arguments not forwarded: %+v", repo.seen)
	}
	var called struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &called); err != nil {
		t.Fatal(err)
	}
	var env intelligence.ToolEnvelope
	if err := json.Unmarshal([]byte(called.Result.Content[0].Text), &env); err != nil {
		t.Fatal(err)
	}
	if env.Meta.EvidenceBasis != intelligence.BasisMixed || len(env.Meta.IgnoredArguments) != 1 || env.Meta.IgnoredArguments[0] != "extra" {
		t.Fatalf("HTTP MCP _meta = %+v", env.Meta)
	}
}

// TestHTTPPlanIDRejected proves the HTTP face refuses plan_id explicitly
// instead of silently returning the deletion listing.
func TestHTTPPlanIDRejected(t *testing.T) {
	ts, _ := newTestHTTPServer(t, Config{AuthToken: "secret"})
	defer ts.Close()
	raw := string(postJSON(t, ts.Client(), ts.URL+"/mcp", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"generate_refactoring_code","arguments":{"plan_id":"abc123abc123"}}}`))
	if !strings.Contains(raw, `"error"`) || !strings.Contains(raw, "stdio MCP server") {
		t.Errorf("plan_id over HTTP must be an explicit error, got %s", raw)
	}
}
