package providers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type testResolver struct {
	value string
	err   error
}

func (r testResolver) Resolve(context.Context, string) (string, error) { return r.value, r.err }

func TestOpenAICompatibleShapesAuthAndUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Errorf("missing auth")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "m" {
			t.Errorf("model shape: %v", body["model"])
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2]}],"usage":{"prompt_tokens":3,"total_tokens":3}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok [e1]"}}],"usage":{"prompt_tokens":2,"completion_tokens":4,"total_tokens":6}}`))
	}))
	defer srv.Close()
	p, err := New(Config{Provider: "local", Model: "m", Endpoint: srv.URL, CredentialRef: "key"}, testResolver{value: "test-secret"}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	emb, err := p.Embed(context.Background(), []string{"x"})
	if err != nil || len(emb.Vectors) != 1 || emb.Usage.TotalTokens != 3 {
		t.Fatalf("embedding=%+v err=%v", emb, err)
	}
	ans, err := p.Answer(context.Background(), AnswerRequest{Question: "q", Evidence: []Evidence{{ID: "e1", Text: "fact"}}})
	if err != nil || ans.Usage.TotalTokens != 6 || len(ans.Citations) != 1 {
		t.Fatalf("answer=%+v err=%v", ans, err)
	}
}

func TestProviderLimitsCitationBoundsAndSecretSafety(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"answer [known] [secret]"}}]}`))
	}))
	defer srv.Close()
	p, err := New(Config{Provider: "local", Model: "m", Endpoint: srv.URL, CredentialRef: "key", MaxResponseBytes: 8}, testResolver{value: "do-not-print"}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, limitErr := p.Prose(context.Background(), "q")
	if limitErr == nil || strings.Contains(limitErr.Error(), "do-not-print") {
		t.Fatalf("limit/secret error=%v", limitErr)
	}
	b, _ := json.Marshal(limitErr)
	if strings.Contains(string(b), "do-not-print") {
		t.Fatalf("secret in json: %s", b)
	}
	p, _ = New(Config{Provider: "local", Model: "m", Endpoint: srv.URL, CredentialRef: "key"}, testResolver{value: "do-not-print"}, srv.Client())
	a, err := p.Answer(context.Background(), AnswerRequest{Question: "q", Evidence: []Evidence{{ID: "known", Text: "fact"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Citations) != 1 || a.Citations[0] != "known" {
		t.Fatalf("citations=%v", a.Citations)
	}
}

func TestProviderUnavailableAndNoCredentialPersistence(t *testing.T) {
	if _, err := New(Config{Provider: "no-such", Model: "m"}, nil, nil); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("err=%v", err)
	}
	const env = "PYRA_PROVIDER_TEST_SECRET"
	_ = os.Setenv(env, "secret")
	defer os.Unsetenv(env)
	p, err := New(Config{Provider: "local", Model: "m", Endpoint: "http://127.0.0.1:1", CredentialRef: env}, EnvCredentials{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Config().CredentialRef, "secret") {
		t.Fatal("credential persisted")
	}
}

func TestProviderCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	p, err := New(Config{Provider: "local", Model: "m", Endpoint: srv.URL, Timeout: time.Second}, nil, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = p.Prose(ctx, "q")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

func TestHostedProviderRejectsSSRFEndpoints(t *testing.T) {
	for _, endpoint := range []string{
		"http://169.254.169.254/latest/meta-data",
		"https://127.0.0.1/private",
		"http://api.openai.com/v1",
		"https://user:secret@example.com",
	} {
		if _, err := New(Config{Provider: "openai", Model: "m", Endpoint: endpoint}, nil, nil); err == nil {
			t.Errorf("accepted unsafe endpoint %q", endpoint)
		}
	}
	if _, err := New(Config{Provider: "openai", Model: "m", Endpoint: "https://gateway.example.test/v1"}, nil, nil); err != nil {
		t.Fatalf("rejected HTTPS public endpoint: %v", err)
	}
}
