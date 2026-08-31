package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

type testRepository struct {
	query func(context.Context, intelligence.QueryRequest) (intelligence.QueryResult, error)
	seen  intelligence.QueryRequest
}

func (r *testRepository) Refresh(context.Context, intelligence.RefreshRequest) (intelligence.RefreshResult, error) {
	return intelligence.RefreshResult{Operation: intelligence.OperationRefresh}, nil
}
func (r *testRepository) Query(ctx context.Context, q intelligence.QueryRequest) (intelligence.QueryResult, error) {
	r.seen = q
	if r.query != nil {
		return r.query(ctx, q)
	}
	return intelligence.QueryResult{Operation: intelligence.OperationQuery}, nil
}
func (r *testRepository) Mutate(context.Context, intelligence.MutateRequest) (intelligence.MutateResult, error) {
	return intelligence.MutateResult{}, errors.New("mutation unavailable")
}
func (r *testRepository) Status(context.Context, intelligence.StatusRequest) (intelligence.StatusResult, error) {
	return intelligence.StatusResult{Operation: intelligence.OperationStatus, Available: true}, nil
}

func newTestHTTPServer(t *testing.T, cfg Config) (*httptest.Server, *testRepository) {
	t.Helper()
	repo := &testRepository{}
	cfg.Repository = repo
	cfg.Logger = log.New(io.Discard, "", 0)
	h, err := NewHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(h), repo
}

func TestHTTPHealthAuthCORSAndBodyLimit(t *testing.T) {
	ts, _ := newTestHTTPServer(t, Config{AuthToken: "secret", AllowedOrigins: []string{"https://allowed.test"}, MaxBodyBytes: 8})
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
	resp, err = http.Get(ts.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("public dashboard shell status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/query", strings.NewReader(`{"text":"x"}`))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing bearer status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	req, _ = http.NewRequest(http.MethodOptions, ts.URL+"/v1/query", nil)
	req.Header.Set("Origin", "https://allowed.test")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "https://allowed.test" {
		t.Fatalf("cors preflight = %d, origin %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	_ = resp.Body.Close()

	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/healthz", nil)
	req.Header.Set("Origin", "https://denied.test")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("denied origin status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/query", bytes.NewReader([]byte(`{"text":"this body is too large"}`)))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request status = %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func TestHTTPRequiresAuthentication(t *testing.T) {
	_, err := NewHandler(Config{Repository: &testRepository{}, Logger: log.New(io.Discard, "", 0)})
	if err == nil || !strings.Contains(err.Error(), "authentication is required") {
		t.Fatalf("missing authentication error = %v", err)
	}
}

func TestHTTPDefaultCORSAllowsOnlyLoopbackSameOrigin(t *testing.T) {
	ts, _ := newTestHTTPServer(t, Config{AuthToken: "secret"})
	defer ts.Close()
	for origin, want := range map[string]int{
		ts.URL:                   http.StatusNoContent,
		"https://malicious.test": http.StatusForbidden,
	} {
		req, _ := http.NewRequest(http.MethodOptions, ts.URL+"/v1/query", nil)
		req.Header.Set("Origin", origin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("origin %q status=%d want=%d", origin, resp.StatusCode, want)
		}
	}

	h, err := NewHandler(Config{Repository: &testRepository{}, AuthToken: "secret", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodOptions, "http://attacker.example/v1/query", nil)
	req.Host = "attacker.example"
	req.Header.Set("Origin", "http://attacker.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("DNS-rebinding same-origin status=%d", rec.Code)
	}
}

func TestHTTPRepositoryRoutesMCPDashboardAndCanonAbsence(t *testing.T) {
	ts, repo := newTestHTTPServer(t, Config{AuthToken: "secret"})
	defer ts.Close()
	client := ts.Client()

	body := bytes.NewBufferString(`{"text":"needle"}`)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/analysis", body)
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || repo.seen.Targets[0] != "analysis" {
		t.Fatalf("repository route status=%d targets=%v", resp.StatusCode, repo.seen.Targets)
	}
	_ = resp.Body.Close()

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Result  struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if listed.JSONRPC != "2.0" || listed.ID != 7 || len(listed.Result.Tools) != 17 {
		t.Fatalf("MCP envelope = %#v, want JSON-RPC id 7 and 17 tools", listed)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":"call-1","method":"tools/call","params":{"name":"search_codebase","arguments":{"text":"needle"}}}`))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var called struct {
		JSONRPC string `json:"jsonrpc"`
		ID      string `json:"id"`
		Result  struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&called); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if called.JSONRPC != "2.0" || called.ID != "call-1" || len(called.Result.Content) != 1 || called.Result.Content[0].Type != "text" || called.Result.Content[0].Text == "" {
		t.Fatalf("MCP call envelope = %#v", called)
	}

	for _, path := range []string{"/dashboard", "/v1/canon", "/v1/approve", "/v1/mutate", "/v1/projection"} {
		req, _ = http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer secret")
		resp, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if path == "/dashboard" {
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") == "" {
				t.Fatalf("dashboard status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
			}
		} else if resp.StatusCode == http.StatusOK {
			t.Fatalf("Canon-like endpoint %s unexpectedly succeeded", path)
		}
		_ = resp.Body.Close()
	}
}

func TestHTTPDomainRoutesUseRepositoryScopedServices(t *testing.T) {
	root := t.TempDir()
	handler, err := NewHandler(Config{Repository: &testRepository{}, Root: root, AuthToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	for _, domain := range []string{"knowledge", "coverage", "security", "workspace"} {
		request, requestErr := http.NewRequest(http.MethodPost, server.URL+"/v1/"+domain, strings.NewReader(`{}`))
		if requestErr != nil {
			t.Fatalf("%s request: %v", domain, requestErr)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer secret")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatalf("%s: %v", domain, err)
		}
		if response.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(response.Body)
			_ = response.Body.Close()
			t.Fatalf("%s status = %d: %s", domain, response.StatusCode, body)
		}
		var payload any
		if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
			t.Fatalf("%s JSON: %v", domain, err)
		}
		_ = response.Body.Close()
	}
}

func TestHTTPTimeoutPropagatesCancellation(t *testing.T) {
	done := make(chan struct{})
	repo := &testRepository{query: func(ctx context.Context, _ intelligence.QueryRequest) (intelligence.QueryResult, error) {
		<-ctx.Done()
		close(done)
		return intelligence.QueryResult{}, ctx.Err()
	}}
	h, err := NewHandler(Config{Repository: repo, AuthToken: "secret", Timeout: 10 * time.Millisecond, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/query", strings.NewReader(`{"text":"x"}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("timeout response = %d", rec.Code)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("repository did not observe cancellation")
	}
}
