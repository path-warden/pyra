package retrieval

import (
	"context"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

// Document is an intelligence-searchable repository artifact.
type Document struct {
	ID, Title, Path, Symbol, Text string
	// Content and Body are accepted aliases for Text for callers integrating
	// parsers that use either conventional name.
	Content, Body string
	Authority     intelligence.AuthorityLabel
	Freshness     intelligence.Freshness
	Evidence      []intelligence.Evidence
}

// Candidate is a result supplied by an optional semantic index.
type Candidate struct {
	ID       string
	Score    float64
	Evidence []intelligence.Evidence
}

// SemanticProvider may enrich deterministic lexical results; it must not be required.
type SemanticProvider interface {
	Candidates(context.Context, string, int) ([]Candidate, error)
}

type SearchOptions struct {
	Limit      int
	Cursor     string
	MaxResults int
	RRFK       float64
	Semantic   SemanticProvider
}
type SearchResult struct {
	Items []intelligence.QueryItem
	Page  intelligence.PageInfo
}

// Search performs deterministic lexical (text, symbol, and path) retrieval and optional RRF fusion.
func Search(ctx context.Context, docs []Document, query string, opts SearchOptions) (SearchResult, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}
	if opts.MaxResults > 0 && limit > opts.MaxResults {
		limit = opts.MaxResults
	}
	if limit < 1 {
		return SearchResult{}, intelligence.ErrInvalidRequest
	}
	start, err := decodeCursor(opts.Cursor)
	if err != nil {
		return SearchResult{}, intelligence.ErrInvalidRequest
	}
	terms := tokenize(query)
	type scored struct {
		d        Document
		score    float64
		ev       []intelligence.Evidence
		lex, sem int
	}
	all := make([]scored, 0, len(docs))
	for _, d := range docs {
		select {
		case <-ctx.Done():
			return SearchResult{}, ctx.Err()
		default:
		}
		score := lexicalScore(d, terms)
		if score > 0 {
			all = append(all, scored{d: d, score: score})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].d.ID < all[j].d.ID
	})
	for i := range all {
		all[i].lex = i + 1
	}
	if opts.Semantic != nil {
		cs, e := opts.Semantic.Candidates(ctx, query, len(docs))
		if e != nil {
			return SearchResult{}, e
		}
		byID := make(map[string]int, len(all))
		for i := range all {
			byID[all[i].d.ID] = i
		}
		sort.Slice(cs, func(i, j int) bool {
			if cs[i].Score != cs[j].Score {
				return cs[i].Score > cs[j].Score
			}
			return cs[i].ID < cs[j].ID
		})
		for rank, c := range cs {
			if i, ok := byID[c.ID]; ok {
				all[i].sem = rank + 1
				all[i].ev = append(all[i].ev, c.Evidence...)
			}
		}
		k := opts.RRFK
		if k <= 0 {
			k = 60
		}
		for i := range all {
			all[i].score = 0
			if all[i].lex > 0 {
				all[i].score += 1 / (k + float64(all[i].lex))
			}
			if all[i].sem > 0 {
				all[i].score += 1 / (k + float64(all[i].sem))
			}
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].score != all[j].score {
				return all[i].score > all[j].score
			}
			return all[i].d.ID < all[j].d.ID
		})
	}
	total := len(all)
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	out := SearchResult{Page: intelligence.PageInfo{Limit: limit, Returned: end - start, Total: total, HasMore: end < total}}
	if end < total {
		out.Page.NextCursor = encodeCursor(end)
	}
	for _, x := range all[start:end] {
		ev := append([]intelligence.Evidence{}, x.d.Evidence...)
		ev = append(ev, x.ev...)
		if len(ev) == 0 {
			ev = []intelligence.Evidence{{ID: x.d.ID, Kind: intelligence.EvidenceFuzzy, Authority: x.d.Authority, Freshness: x.d.Freshness, Path: x.d.Path, Symbol: x.d.Symbol}}
		}
		text := x.d.Text
		if text == "" {
			text = x.d.Content
			if text == "" {
				text = x.d.Body
			}
		}
		out.Items = append(out.Items, intelligence.QueryItem{ID: x.d.ID, Title: x.d.Title, Summary: text, Score: x.score, Path: x.d.Path, Symbol: x.d.Symbol, Authority: x.d.Authority, Freshness: x.d.Freshness, Evidence: stableEvidence(ev)})
	}
	return out, nil
}
func lexicalScore(d Document, terms []string) float64 {
	if d.Text == "" {
		d.Text = d.Content
		if d.Text == "" {
			d.Text = d.Body
		}
	}
	if len(terms) == 0 {
		return 0
	}
	fields := []string{strings.ToLower(d.Text), strings.ToLower(d.Title), strings.ToLower(d.Symbol), strings.ToLower(d.Path)}
	score := 0.0
	for _, t := range terms {
		for i, f := range fields {
			n := strings.Count(f, t)
			if n > 0 {
				w := 1.0
				if i == 1 {
					w = 3
				}
				if i == 2 {
					w = 4
				}
				if i == 3 {
					w = 2
				}
				score += w * float64(n)
			}
		}
	}
	return score
}
func tokenize(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
func encodeCursor(n int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d", n)))
}
func decodeCursor(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	b, e := base64.RawURLEncoding.DecodeString(s)
	if e != nil {
		return 0, e
	}
	var n int
	if _, e = fmt.Sscanf(string(b), "%d", &n); e != nil || n < 0 {
		return 0, fmt.Errorf("cursor")
	}
	return n, nil
}
func stableEvidence(in []intelligence.Evidence) []intelligence.Evidence {
	sort.SliceStable(in, func(i, j int) bool {
		a, b := in[i], in[j]
		ai := a.ID + "\x00" + a.Path + "\x00" + a.Symbol
		bi := b.ID + "\x00" + b.Path + "\x00" + b.Symbol
		return ai < bi
	})
	return in
}

// BatchQuery executes independent queries with bounded result count and stable output order.
// SearchDocuments is a descriptive alias for Search.
func SearchDocuments(ctx context.Context, docs []Document, query string, opts SearchOptions) (SearchResult, error) {
	return Search(ctx, docs, query, opts)
}

// BatchContext executes a bounded batch of context queries.
func BatchContext(ctx context.Context, docs []Document, queries []string, opts SearchOptions) ([]SearchResult, error) {
	return BatchQuery(ctx, docs, queries, opts)
}
func BatchQuery(ctx context.Context, docs []Document, queries []string, opts SearchOptions) ([]SearchResult, error) {
	out := make([]SearchResult, len(queries))
	for i, q := range queries {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		r, e := Search(ctx, docs, q, opts)
		if e != nil {
			return nil, e
		}
		out[i] = r
	}
	return out, nil
}
