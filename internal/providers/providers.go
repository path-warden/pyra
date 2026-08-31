// Package providers contains optional, network-isolated model provider adapters.
package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// CredentialResolver resolves a reference without persisting or exposing the credential.
type CredentialResolver interface {
	Resolve(context.Context, string) (string, error)
}
type EnvCredentials struct{}

func (EnvCredentials) Resolve(_ context.Context, ref string) (string, error) {
	if ref == "" {
		return "", errors.New("credential reference is empty")
	}
	v := os.Getenv(ref)
	if v == "" {
		return "", errors.New("credential unavailable")
	}
	return v, nil
}

type Config struct {
	Provider         string        `json:"provider"`
	Model            string        `json:"model"`
	Endpoint         string        `json:"endpoint,omitempty"`
	CredentialRef    string        `json:"credential_ref,omitempty"`
	Timeout          time.Duration `json:"timeout,omitempty"`
	MaxResponseBytes int64         `json:"max_response_bytes,omitempty"`
	MaxRetries       int           `json:"max_retries,omitempty"`
}

// Keyring is the caller-owned credential lookup seam. Implementations must not persist here.
type Keyring interface{ CredentialResolver }
type Usage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	EstimatedCostUSD float64 `json:"estimated_cost_usd"`
	CostEstimated    bool    `json:"cost_estimated"`
}
type EmbeddingResult struct {
	Vectors [][]float64 `json:"vectors"`
	Usage   Usage       `json:"usage"`
}
type Candidate struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
	Text  string  `json:"text"`
}
type CandidateResult struct {
	Candidates []Candidate `json:"candidates"`
	Usage      Usage       `json:"usage"`
}
type Evidence struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}
type AnswerRequest struct {
	Question  string
	Evidence  []Evidence
	MaxTokens int
}
type AnswerResult struct {
	Text      string   `json:"text"`
	Citations []string `json:"citations"`
	Usage     Usage    `json:"usage"`
}
type ProseResult struct {
	Text  string `json:"text"`
	Usage Usage  `json:"usage"`
}

// Provider is the common seam shared by local and hosted adapters.
type Provider interface {
	Embed(context.Context, []string) (EmbeddingResult, error)
	Candidates(context.Context, string, []string) (CandidateResult, error)
	Answer(context.Context, AnswerRequest) (AnswerResult, error)
	Prose(context.Context, string) (ProseResult, error)
	Config() Config
}

// Error never includes credentials, request bodies, or authorization headers.
type Error struct {
	Code       string `json:"code,omitempty"`
	Provider   string `json:"provider"`
	Operation  string `json:"operation"`
	StatusCode int    `json:"status_code,omitempty"`
	Err        error  `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	prefix := "provider " + e.Provider + " " + e.Operation + " failed"
	if e.Code != "" {
		prefix += " (" + e.Code + ")"
	}
	if e.StatusCode != 0 {
		prefix += fmt.Sprintf(" (status %d)", e.StatusCode)
	}
	return prefix
}
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func New(c Config, r CredentialResolver, hc *http.Client) (Provider, error) {
	if c.Provider == "" {
		return nil, &Error{Code: "unavailable", Operation: "configure", Err: errors.New("provider unavailable")}
	}
	if c.Model == "" {
		return nil, &Error{Provider: c.Provider, Operation: "configure", Err: errors.New("model is required")}
	}
	switch strings.ToLower(c.Provider) {
	case "openai", "openrouter", "anthropic", "gemini", "local", "openai-compatible":
	default:
		return nil, &Error{Code: "unavailable", Provider: c.Provider, Operation: "configure", Err: errors.New("provider unavailable")}
	}
	if err := validateEndpoint(c.Provider, c.Endpoint); err != nil {
		return nil, &Error{Code: "invalid_endpoint", Provider: c.Provider, Operation: "configure", Err: err}
	}
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	if c.MaxResponseBytes <= 0 {
		c.MaxResponseBytes = 2 << 20
	}
	if c.MaxRetries < 0 {
		c.MaxRetries = 0
	}
	if c.MaxRetries > 3 {
		c.MaxRetries = 3
	}
	if hc == nil {
		hc = http.DefaultClient
	}
	p := &adapter{cfg: c, resolver: r, client: hc}
	return p, nil
}

func validateEndpoint(provider, endpoint string) error {
	if endpoint == "" {
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("provider endpoint must be an absolute HTTP(S) URL without user information")
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	private := host == "localhost" || (ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()))
	if strings.EqualFold(provider, "local") {
		if !private {
			return errors.New("local provider endpoint must be loopback or private")
		}
		return nil
	}
	if u.Scheme != "https" || private {
		return errors.New("hosted provider endpoint must use HTTPS and cannot target a private address")
	}
	return nil
}

// NewOpenAICompatible constructs either a local endpoint or a compatible hosted endpoint.
func NewOpenAICompatible(c Config, r CredentialResolver, hc *http.Client) (Provider, error) {
	if c.Provider == "" {
		c.Provider = "local"
	}
	return New(c, r, hc)
}
func NewOpenAI(c Config, r CredentialResolver, hc *http.Client) (Provider, error) {
	c.Provider = "openai"
	return New(c, r, hc)
}
func NewAnthropic(c Config, r CredentialResolver, hc *http.Client) (Provider, error) {
	c.Provider = "anthropic"
	return New(c, r, hc)
}
func NewGemini(c Config, r CredentialResolver, hc *http.Client) (Provider, error) {
	c.Provider = "gemini"
	return New(c, r, hc)
}
func NewOpenRouter(c Config, r CredentialResolver, hc *http.Client) (Provider, error) {
	c.Provider = "openrouter"
	return New(c, r, hc)
}
func (p *adapter) Config() Config { return p.cfg }

// Available reports configured provider names in stable order; it never probes the network.
func Available(configs []Config) []string {
	out := make([]string, 0, len(configs))
	for _, c := range configs {
		if c.Provider != "" {
			out = append(out, c.Provider)
		}
	}
	sort.Strings(out)
	return out
}
