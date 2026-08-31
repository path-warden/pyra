package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type adapter struct {
	cfg      Config
	resolver CredentialResolver
	client   *http.Client
}

var _ Provider = (*adapter)(nil)

func (p *adapter) endpoint(path string) string {
	e := strings.TrimRight(p.cfg.Endpoint, "/")
	if e == "" {
		switch strings.ToLower(p.cfg.Provider) {
		case "openrouter":
			e = "https://openrouter.ai/api/v1"
		case "openai":
			e = "https://api.openai.com/v1"
		case "anthropic":
			e = "https://api.anthropic.com/v1"
		case "gemini":
			e = "https://generativelanguage.googleapis.com/v1beta"
		case "local", "openai-compatible":
			e = "http://127.0.0.1:11434/v1"
		}
	}
	return e + path
}
func (p *adapter) key(ctx context.Context) (string, error) {
	if p.cfg.CredentialRef == "" {
		if p.cfg.Provider == "local" || p.cfg.Provider == "openai-compatible" {
			return "", nil
		}
		return "", errors.New("credential unavailable")
	}
	if p.resolver == nil {
		return "", errors.New("credential unavailable")
	}
	v, err := p.resolver.Resolve(ctx, p.cfg.CredentialRef)
	if err != nil {
		return "", errors.New("credential unavailable")
	}
	return v, nil
}
func retryDelay(ctx context.Context, n int) error {
	timer := time.NewTimer(time.Duration(n+1) * 25 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func usageValues(prompt, completion, total int) Usage {
	if total == 0 {
		total = prompt + completion
	}
	return Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total, CostEstimated: true}
}

func (p *adapter) call(ctx context.Context, op, path string, body any) ([]byte, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, 0, &Error{Provider: p.cfg.Provider, Operation: op, Err: err}
	}
	key, err := p.key(ctx)
	if err != nil {
		return nil, 0, &Error{Provider: p.cfg.Provider, Operation: op, Err: err}
	}
	for n := 0; n <= p.cfg.MaxRetries; n++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint(path), bytes.NewReader(raw))
		if err != nil {
			return nil, 0, &Error{Provider: p.cfg.Provider, Operation: op, Err: err}
		}
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			switch strings.ToLower(p.cfg.Provider) {
			case "gemini":
				req.Header.Set("x-goog-api-key", key)
			case "anthropic":
				req.Header.Set("x-api-key", key)
				req.Header.Set("anthropic-version", "2023-06-01")
			default:
				req.Header.Set("Authorization", "Bearer "+key)
			}
		}
		cctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
		resp, err := p.client.Do(req.WithContext(cctx))
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			if n < p.cfg.MaxRetries {
				if err := retryDelay(ctx, n); err != nil {
					return nil, 0, err
				}
				continue
			}
			return nil, 0, &Error{Provider: p.cfg.Provider, Operation: op, Err: err}
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, p.cfg.MaxResponseBytes+1))
		if closeErr := resp.Body.Close(); readErr == nil {
			readErr = closeErr
		}
		cancel()
		if int64(len(data)) > p.cfg.MaxResponseBytes {
			return nil, resp.StatusCode, &Error{Provider: p.cfg.Provider, Operation: op, StatusCode: resp.StatusCode, Err: errors.New("response exceeds limit")}
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if readErr != nil {
				return nil, resp.StatusCode, &Error{Provider: p.cfg.Provider, Operation: op, Err: readErr}
			}
			return data, resp.StatusCode, nil
		}
		if (resp.StatusCode == 429 || resp.StatusCode >= 500) && n < p.cfg.MaxRetries {
			if err := retryDelay(ctx, n); err != nil {
				return nil, 0, err
			}
			continue
		}
		return nil, resp.StatusCode, &Error{Provider: p.cfg.Provider, Operation: op, StatusCode: resp.StatusCode, Err: errors.New("provider request failed")}
	}
	return nil, 0, &Error{Provider: p.cfg.Provider, Operation: op, Err: errors.New("provider request failed")}
}
func (p *adapter) Embed(ctx context.Context, input []string) (EmbeddingResult, error) {
	if len(input) == 0 {
		return EmbeddingResult{}, nil
	}
	body := map[string]any{"model": p.cfg.Model, "input": input}
	path := "/embeddings"
	if strings.EqualFold(p.cfg.Provider, "gemini") {
		path = "/models/" + p.cfg.Model + ":batchEmbedContents"
		body = map[string]any{"requests": func() []any {
			a := make([]any, len(input))
			for i, s := range input {
				a[i] = map[string]any{"model": "models/" + p.cfg.Model, "content": map[string]any{"parts": []any{map[string]string{"text": s}}}}
			}
			return a
		}()}
	}
	b, _, err := p.call(ctx, "embed", path, body)
	if err != nil {
		return EmbeddingResult{}, err
	}
	var x struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
		Embeddings []struct {
			Values []float64 `json:"values"`
		} `json:"embeddings"`
	}
	if err = json.Unmarshal(b, &x); err != nil {
		return EmbeddingResult{}, &Error{Provider: p.cfg.Provider, Operation: "embed", Err: err}
	}
	out := make([][]float64, 0, len(input))
	if len(x.Embeddings) > 0 {
		for _, e := range x.Embeddings {
			out = append(out, e.Values)
		}
	} else {
		sort.Slice(x.Data, func(i, j int) bool { return x.Data[i].Index < x.Data[j].Index })
		for _, e := range x.Data {
			out = append(out, e.Embedding)
		}
	}
	return EmbeddingResult{Vectors: out, Usage: usageValues(x.Usage.PromptTokens, 0, x.Usage.TotalTokens)}, nil
}
func (p *adapter) chat(ctx context.Context, prompt string, max int) (string, Usage, error) {
	body := map[string]any{"model": p.cfg.Model, "messages": []any{map[string]string{"role": "user", "content": prompt}}}
	if max > 0 {
		body["max_tokens"] = max
	}
	path := "/chat/completions"
	if strings.EqualFold(p.cfg.Provider, "anthropic") {
		path = "/messages"
		body = map[string]any{"model": p.cfg.Model, "max_tokens": max, "messages": []any{map[string]string{"role": "user", "content": prompt}}}
	}
	if strings.EqualFold(p.cfg.Provider, "gemini") {
		path = "/models/" + p.cfg.Model + ":generateContent"
		body = map[string]any{"contents": []any{map[string]any{"parts": []any{map[string]string{"text": prompt}}}}}
	}
	b, _, err := p.call(ctx, "generate", path, body)
	if err != nil {
		return "", Usage{}, err
	}
	var x struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	}
	if err = json.Unmarshal(b, &x); err != nil {
		return "", Usage{}, err
	}
	text := ""
	if len(x.Choices) > 0 {
		text = x.Choices[0].Message.Content
	}
	if text == "" && len(x.Content) > 0 {
		text = x.Content[0].Text
	}
	if text == "" && len(x.Candidates) > 0 && len(x.Candidates[0].Content.Parts) > 0 {
		text = x.Candidates[0].Content.Parts[0].Text
	}
	u := usageValues(x.Usage.PromptTokens, x.Usage.CompletionTokens, x.Usage.TotalTokens)
	if u.TotalTokens == 0 {
		u = usageValues(x.InputTokens, x.OutputTokens, 0)
	}
	return text, u, nil
}
func (p *adapter) Prose(ctx context.Context, prompt string) (ProseResult, error) {
	t, u, e := p.chat(ctx, prompt, 0)
	return ProseResult{Text: t, Usage: u}, e
}
func (p *adapter) Candidates(ctx context.Context, query string, texts []string) (CandidateResult, error) {
	if len(texts) == 0 {
		return CandidateResult{}, nil
	}
	prompt := "Select relevant candidates for query: " + query + "\n"
	for i, t := range texts {
		prompt += strconv.Itoa(i) + ": " + t + "\n"
	}
	t, u, e := p.chat(ctx, prompt, 0)
	if e != nil {
		return CandidateResult{}, e
	}
	out := make([]Candidate, len(texts))
	for i, s := range texts {
		out[i] = Candidate{ID: strconv.Itoa(i), Text: s}
	}
	if t != "" {
		for i := range out {
			out[i].Score = float64(len(out) - i)
		}
	}
	return CandidateResult{Candidates: out, Usage: u}, nil
}
func (p *adapter) Answer(ctx context.Context, r AnswerRequest) (AnswerResult, error) {
	if strings.TrimSpace(r.Question) == "" {
		return AnswerResult{}, errors.New("question is required")
	}
	var b strings.Builder
	b.WriteString("Answer only from supplied evidence. Cite sources with [id].\nQuestion: " + r.Question + "\nEvidence:\n")
	allowed := map[string]bool{}
	for _, e := range r.Evidence {
		allowed[e.ID] = true
		fmt.Fprintf(&b, "[%s] %s\n", e.ID, e.Text)
	}
	t, u, e := p.chat(ctx, b.String(), r.MaxTokens)
	if e != nil {
		return AnswerResult{}, e
	}
	cits := []string{}
	seen := map[string]bool{}
	for i := 0; i < len(t); {
		j := strings.Index(t[i:], "[")
		if j < 0 {
			break
		}
		j += i
		k := strings.Index(t[j:], "]")
		if k < 0 {
			break
		}
		k += j
		id := t[j+1 : k]
		if allowed[id] && !seen[id] {
			cits = append(cits, id)
			seen[id] = true
		}
		i = k + 1
	}
	sort.Strings(cits)
	return AnswerResult{Text: t, Citations: cits, Usage: u}, nil
}
