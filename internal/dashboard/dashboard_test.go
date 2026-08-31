package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerServesDeterministicEmbeddedAssets(t *testing.T) {
	t.Parallel()
	h := Handler()

	for _, test := range []struct {
		path, contentType, cache string
	}{
		{"/dashboard", "text/html; charset=utf-8", "no-store"},
		{"/dashboard/", "text/html; charset=utf-8", "no-store"},
		{"/dashboard/dashboard.css", "text/css; charset=utf-8", "public, max-age=86400"},
		{"/dashboard/dashboard.js", "text/javascript; charset=utf-8", "public, max-age=86400"},
	} {
		t.Run(test.path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			response := httptest.NewRecorder()
			h.ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
			if got := response.Header().Get("Content-Type"); got != test.contentType {
				t.Errorf("Content-Type = %q, want %q", got, test.contentType)
			}
			if got := response.Header().Get("Cache-Control"); got != test.cache {
				t.Errorf("Cache-Control = %q, want %q", got, test.cache)
			}
			etag := response.Header().Get("ETag")
			if etag == "" {
				t.Fatal("ETag is empty")
			}

			conditional := httptest.NewRequest(http.MethodGet, test.path, nil)
			conditional.Header.Set("If-None-Match", etag)
			notModified := httptest.NewRecorder()
			h.ServeHTTP(notModified, conditional)
			if notModified.Code != http.StatusNotModified {
				t.Errorf("conditional status = %d, want %d", notModified.Code, http.StatusNotModified)
			}
			if notModified.Body.Len() != 0 {
				t.Errorf("conditional response body length = %d, want 0", notModified.Body.Len())
			}
		})
	}
}

func TestHandlerSetsBrowserSecurityPolicy(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodGet, "/dashboard/", nil)
	response := httptest.NewRecorder()
	Handler().ServeHTTP(response, request)

	policy := response.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'", "frame-ancestors 'none'", "base-uri 'none'"} {
		if !strings.Contains(policy, directive) {
			t.Errorf("Content-Security-Policy %q does not contain %q", policy, directive)
		}
	}
	if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := response.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", got)
	}
}

func TestHandlerSupportsHeadAndRejectsOtherMethods(t *testing.T) {
	t.Parallel()
	h := Handler()

	head := httptest.NewRecorder()
	h.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/dashboard/dashboard.js", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD response = status %d, body length %d; want 200 and empty body", head.Code, head.Body.Len())
	}

	post := httptest.NewRecorder()
	h.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/dashboard", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want %d", post.Code, http.StatusMethodNotAllowed)
	}
	if got := post.Header().Get("Allow"); got != "GET, HEAD" {
		t.Errorf("Allow = %q, want %q", got, "GET, HEAD")
	}

	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/dashboard/unknown", nil))
	if missing.Code != http.StatusNotFound {
		t.Errorf("missing asset status = %d, want %d", missing.Code, http.StatusNotFound)
	}
}

func TestEmbeddedDashboardUsesOnlyReadAndRefreshAPIs(t *testing.T) {
	t.Parallel()
	javascript, err := files.ReadFile("dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	source := string(javascript)
	for _, path := range []string{"/v1/status", "/v1/query", "/v1/refresh", "/v1/knowledge", "/v1/analysis", "/v1/coverage", "/v1/security", "/v1/workspace"} {
		if !strings.Contains(source, path) {
			t.Errorf("dashboard JavaScript does not reference required API %q", path)
		}
	}
	for _, forbidden := range []string{"/v1/mutate", "/v1/canon", "/v1/approval", "/v1/projection"} {
		if strings.Contains(source, forbidden) {
			t.Errorf("dashboard JavaScript contains forbidden mutation API %q", forbidden)
		}
	}
}
