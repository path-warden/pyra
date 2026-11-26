// Package tokens provides token estimation for LLM context management.
package tokens

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/pkoukk/tiktoken-go"
)

// Estimator provides token count estimation for text.
type Estimator struct {
	enc  *tiktoken.Tiktoken
	once sync.Once
	err  error
	// offline forbids downloading the BPE file (see NewOfflineEstimator).
	offline bool
}

// encodingName is the tiktoken encoding used (cl100k_base for GPT-4/Claude).
const encodingName = "cl100k_base"

// encodingURL is where tiktoken fetches the cl100k_base ranks on first use.
const encodingURL = "https://openaipublic.blob.core.windows.net/encodings/cl100k_base.tiktoken"

// fallbackRatio is chars per token when tiktoken unavailable.
const fallbackRatio = 4

// NewEstimator creates a token estimator.
func NewEstimator() *Estimator {
	return &Estimator{}
}

// NewOfflineEstimator creates the same estimator, but one that never performs
// network access: it uses the cl100k_base encoding only when tiktoken's local
// cache already holds it, and otherwise the chars-per-token fallback. MCP
// response budgeting uses it (OKF-6XT62SP2VB99 REQ-405, REQ-705).
func NewOfflineEstimator() *Estimator {
	return &Estimator{offline: true}
}

// FallbackRatio is the characters-per-token ratio used without tiktoken; it
// converts character budgets to token budgets.
const FallbackRatio = fallbackRatio

// bpeCached reports whether tiktoken's cache already holds the encoding file,
// mirroring tiktoken-go's cache location (TIKTOKEN_CACHE_DIR,
// DATA_GYM_CACHE_DIR, or <tmp>/data-gym-cache, keyed by SHA-1 of the URL).
func bpeCached() bool {
	dir := strings.TrimSpace(os.Getenv("TIKTOKEN_CACHE_DIR"))
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("DATA_GYM_CACHE_DIR"))
	}
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "data-gym-cache")
	}
	fi, err := os.Stat(filepath.Join(dir, fmt.Sprintf("%x", sha1.Sum([]byte(encodingURL))))) //nolint:gosec // cache key, not a security use; mirrors tiktoken-go
	return err == nil && fi.Mode().IsRegular()
}

// init lazily initializes the tiktoken encoder.
func (e *Estimator) init() {
	e.once.Do(func() {
		if e.offline && !bpeCached() {
			return // fallback ratio; never download
		}
		e.enc, e.err = tiktoken.GetEncoding(encodingName)
	})
}

// Count returns estimated token count for text.
func (e *Estimator) Count(text string) int {
	e.init()
	if e.enc == nil {
		return e.fallbackCount(text)
	}
	tokens := e.enc.Encode(text, nil, nil)
	return len(tokens)
}

// CountJSON returns estimated tokens for JSON-serialized data.
func (e *Estimator) CountJSON(v any) int {
	data, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return e.Count(string(data))
}

// Truncate truncates text to fit within token budget.
// Returns truncated text and whether truncation occurred.
func (e *Estimator) Truncate(text string, budget int) (string, bool) {
	if budget <= 0 {
		return text, false
	}

	e.init()
	if e.enc == nil {
		return e.fallbackTruncate(text, budget)
	}

	tokens := e.enc.Encode(text, nil, nil)
	if len(tokens) <= budget {
		return text, false
	}

	// Truncate tokens and decode back
	truncated := tokens[:budget]
	result := e.enc.Decode(truncated)
	return result, true
}

// TruncateToSection truncates text at section boundaries to fit budget.
// Prefers truncating at ## or ### headers for cleaner breaks.
func (e *Estimator) TruncateToSection(text string, budget int) (string, bool) {
	if budget <= 0 {
		return text, false
	}

	currentTokens := e.Count(text)
	if currentTokens <= budget {
		return text, false
	}

	// Find section boundaries (## headers)
	lines := strings.Split(text, "\n")
	var result strings.Builder
	var lastGoodBreak int

	for i, line := range lines {
		testText := result.String() + line + "\n"
		tokens := e.Count(testText)

		if tokens > budget {
			// Use last good break point if we have one
			if lastGoodBreak > 0 {
				breakLines := lines[:lastGoodBreak]
				return strings.Join(breakLines, "\n"), true
			}
			// Otherwise truncate at current position
			if result.Len() > 0 {
				return strings.TrimRight(result.String(), "\n"), true
			}
			// Fall back to token-level truncation
			return e.Truncate(text, budget)
		}

		result.WriteString(line)
		result.WriteString("\n")

		// Track section boundaries as good break points
		if strings.HasPrefix(strings.TrimSpace(line), "##") {
			lastGoodBreak = i
		}
	}

	return text, false
}

// fallbackCount estimates tokens using character ratio.
func (e *Estimator) fallbackCount(text string) int {
	return (len(text) + fallbackRatio - 1) / fallbackRatio
}

// fallbackTruncate truncates using character ratio.
func (e *Estimator) fallbackTruncate(text string, budget int) (string, bool) {
	maxChars := budget * fallbackRatio
	if len(text) <= maxChars {
		return text, false
	}
	return text[:maxChars], true
}

// Available returns true if tiktoken encoding is available.
func (e *Estimator) Available() bool {
	e.init()
	return e.enc != nil
}
