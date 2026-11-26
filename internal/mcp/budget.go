package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/tokens"
	"github.com/mark3labs/mcp-go/mcp"
)

// Omission records what response budgeting removed from an intelligence tool
// result (OKF-6XT62SP2VB99 REQ-403, REQ-404); see intelligence.Omission.
type Omission = intelligence.Omission

// RetryFunc builds the arguments that retrieve the removed tail of the list
// at path, given how many entries were kept and removed.
type RetryFunc func(path string, kept, removed int) map[string]any

// minElide is the shortest string worth eliding: shorter strings would not
// shrink once replaced by the "[elided N chars]" marker.
const minElide = 48

// Shed reduces env (a decoded tool envelope with "result" and "_meta") until
// its indented JSON fits budgetTokens under est. It removes whole entries
// from the tail of each list path in order (paths are relative to
// env["result"]), then elides the longest string fields of what remains. The
// omissions are recorded in env["_meta"]["omitted"] and returned. Shed never
// fails: at worst it returns the most reduced envelope it could build, which
// is always valid JSON (REQ-401, REQ-402, REQ-404).
func Shed(env map[string]any, order []string, budgetTokens int, est func(string) int, retry RetryFunc) (map[string]any, []Omission) {
	var omitted []Omission
	fitsWith := func(o []Omission) bool {
		setOmitted(env, nonZero(o))
		return est(marshalIndent(env)) <= budgetTokens
	}
	fits := func() bool { return fitsWith(omitted) }
	if fits() {
		setOmitted(env, nil)
		return env, nil
	}
	result, _ := env["result"].(map[string]any)
	perUnit := entryCost(env, result, order, est)
	for _, path := range order {
		get, set := listAt(result, path)
		if get == nil {
			continue
		}
		list := get()
		if len(list) == 0 || (path == "items" && len(list) == 1) {
			continue // a lone item is elided, not dropped (REQ-404)
		}
		// Largest kept prefix that fits, by binary search (fits is monotone
		// in the number of kept entries).
		idx := len(omitted)
		omitted = append(omitted, Omission{Class: path})
		try := func(keep int) bool {
			set(list[:keep])
			omitted[idx].Count = len(list) - keep
			omitted[idx].Retry = nil
			if retry != nil && keep < len(list) {
				omitted[idx].Retry = retry(path, keep, len(list)-keep)
			}
			if path == "items" {
				setReturned(result, keep, len(list))
			}
			return fits()
		}
		lo, hi := 0, len(list)-1 // the full list is known not to fit
		if path == "items" {
			// Keep one item: an oversized single item is elided, not dropped
			// (REQ-404).
			lo = 1
		}
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if try(mid) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if try(lo) {
			chunkRetries(env, result, order, omitted, budgetTokens, perUnit, est, retry)
			if fits() {
				omitted = nonZero(omitted)
				setOmitted(env, omitted)
				return env, omitted
			}
			break
		}
	}
	chunkRetries(env, result, order, omitted, budgetTokens, perUnit, est, retry)
	omitted = nonZero(omitted)
	omitted, ok := elideFields(result, omitted, fitsWith)
	if !ok {
		omitted = truncateNested(result, omitted, fitsWith)
	}
	omitted = nonZero(omitted)
	setOmitted(env, omitted)
	return env, omitted
}

// entryCost estimates the tokens one offset step adds to a response: the sum,
// over the shed lists, of each list's average in-place entry cost (measured
// inside the envelope, so nesting indentation is included).
func entryCost(env, result map[string]any, order []string, est func(string) int) float64 {
	total := 0.0
	full := est(marshalIndent(env))
	for _, path := range order {
		get, set := listAt(result, path)
		if get == nil {
			continue
		}
		list := get()
		if len(list) == 0 {
			continue
		}
		set([]any{})
		total += float64(full-est(marshalIndent(env))) / float64(len(list))
		set(list)
	}
	return total
}

// chunkRetries sizes each list omission's retry so the retried response is
// expected to fit the budget: a retry fetches the next chunk of removed
// entries, and callers advance offset by limit until count are retrieved.
func chunkRetries(env, result map[string]any, order []string, omitted []Omission, budget int, perUnit float64, est func(string) int, retry RetryFunc) {
	if retry == nil || perUnit <= 0 {
		return
	}
	// Base cost: the envelope with every shed list emptied.
	saved := map[string][]any{}
	for _, path := range order {
		if get, set := listAt(result, path); get != nil {
			saved[path] = get()
			set([]any{})
		}
	}
	base := est(marshalIndent(env))
	for path, list := range saved {
		_, set := listAt(result, path)
		set(list)
	}
	chunk := int(float64(budget-base) * 0.9 / perUnit)
	if chunk < 1 {
		chunk = 1
	}
	for i := range omitted {
		o := &omitted[i]
		kept, ok := saved[o.Class]
		if !ok || o.Count == 0 {
			continue
		}
		limit := o.Count
		if limit > chunk {
			limit = chunk
		}
		o.Retry = retry(o.Class, len(kept), limit)
	}
}

// elideFields replaces the longest string leaves with "[elided N chars]",
// longest first, recording one omission per field name. The number of
// fields to elide is found by binary search (fitting is monotone in it), so
// the envelope is measured O(log n) times rather than once per field.
func elideFields(result map[string]any, omitted []Omission, fits func([]Omission) bool) ([]Omission, bool) {
	type leaf struct {
		key, path string
		orig      string
		set       func(string)
	}
	var leaves []leaf
	var walk func(v any, path string)
	walk = func(v any, path string) {
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				k := k
				if s, ok := x[k].(string); ok && len(s) >= minElide {
					leaves = append(leaves, leaf{key: k, path: path + "." + k, orig: s, set: func(v string) { x[k] = v }})
					continue
				}
				walk(x[k], path+"."+k)
			}
		case []any:
			for i := range x {
				i := i
				if s, ok := x[i].(string); ok && len(s) >= minElide {
					leaves = append(leaves, leaf{key: lastKey(path), path: fmt.Sprintf("%s[%d]", path, i), orig: s, set: func(v string) { x[i] = v }})
					continue
				}
				walk(x[i], fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	walk(result, "result")
	if len(leaves) == 0 {
		return omitted, fits(omitted)
	}
	sort.SliceStable(leaves, func(i, j int) bool {
		if len(leaves[i].orig) != len(leaves[j].orig) {
			return len(leaves[i].orig) > len(leaves[j].orig)
		}
		return leaves[i].path < leaves[j].path
	})
	base := append([]Omission(nil), omitted...)
	apply := func(k int) bool {
		omitted = append(omitted[:0:0], base...)
		byClass := map[string]int{}
		for i, l := range leaves {
			if i >= k {
				l.set(l.orig)
				continue
			}
			l.set(fmt.Sprintf("[elided %d chars]", len(l.orig)))
			class := "field:" + l.key
			if j, ok := byClass[class]; ok {
				omitted[j].Count++
			} else {
				byClass[class] = len(omitted)
				omitted = append(omitted, Omission{Class: class, Count: 1})
			}
		}
		return fits(omitted)
	}
	if !apply(len(leaves)) {
		return omitted, false
	}
	lo, hi := 1, len(leaves)
	for lo < hi {
		mid := (lo + hi) / 2
		if apply(mid) {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	ok := apply(lo)
	return omitted, ok
}

// truncateNested is the last resort when shedding and elision do not fit:
// it repeatedly trims the largest remaining list anywhere in the result (for
// example evidence inside the one kept item) to the longest prefix that
// fits, recording each as a `list:<path>` omission. It stops when the result
// fits or no list is left to trim.
func truncateNested(result map[string]any, omitted []Omission, fits func([]Omission) bool) []Omission {
	for iter := 0; iter < 64; iter++ {
		var bestPath string
		var bestSize int
		var bestSet func([]any)
		var bestList []any
		// Single-element lists are trimmed only when no longer list is left,
		// and the lone kept `items` entry last of all, so the content inside
		// it is cut first (REQ-404).
		allowSingle, allowItems := false, false
		var walk func(v any, path string, set func([]any))
		walk = func(v any, path string, set func([]any)) {
			switch x := v.(type) {
			case map[string]any:
				keys := make([]string, 0, len(x))
				for k := range x {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					k := k
					walk(x[k], strings.TrimPrefix(path+"."+k, "."), func(l []any) { x[k] = l })
				}
			case []any:
				if (len(x) > 1 || (allowSingle && len(x) == 1)) && set != nil && (allowItems || path != "items") {
					if n := len(marshalIndent(x)); n > bestSize || (n == bestSize && path < bestPath) {
						bestPath, bestSize, bestSet, bestList = path, n, set, x
					}
				}
				for i := range x {
					walk(x[i], fmt.Sprintf("%s[%d]", path, i), nil)
				}
			}
		}
		walk(result, "", nil)
		if bestSet == nil {
			allowSingle = true
			walk(result, "", nil)
		}
		if bestSet == nil {
			allowItems = true
			walk(result, "", nil)
		}
		if bestSet == nil {
			return omitted
		}
		idx := len(omitted)
		omitted = append(omitted, Omission{Class: "list:" + bestPath})
		try := func(keep int) bool {
			bestSet(bestList[:keep])
			omitted[idx].Count = len(bestList) - keep
			return fits(omitted)
		}
		lo, hi := 0, len(bestList)-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if try(mid) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if try(lo) {
			return omitted
		}
	}
	return omitted
}

// nonZero drops omissions that removed nothing.
func nonZero(omitted []Omission) []Omission {
	out := omitted[:0:0]
	for _, o := range omitted {
		if o.Count > 0 {
			out = append(out, o)
		}
	}
	return out
}

func lastKey(path string) string {
	if i := strings.LastIndexAny(path, ".]"); i >= 0 && i+1 < len(path) {
		return path[i+1:]
	}
	return path
}

// listAt resolves a dot path under result to a list getter and setter; nil
// when the path does not name a list.
func listAt(result map[string]any, path string) (func() []any, func([]any)) {
	if result == nil {
		return nil, nil
	}
	keys := strings.Split(path, ".")
	parent := result
	for _, k := range keys[:len(keys)-1] {
		next, ok := parent[k].(map[string]any)
		if !ok {
			return nil, nil
		}
		parent = next
	}
	last := keys[len(keys)-1]
	if _, ok := parent[last].([]any); !ok {
		return nil, nil
	}
	return func() []any { l, _ := parent[last].([]any); return l },
		func(l []any) { parent[last] = l }
}

func setReturned(result map[string]any, kept, total int) {
	page, ok := result["page"].(map[string]any)
	if !ok {
		return
	}
	page["returned"] = kept
	if kept < total {
		page["has_more"] = true
	}
}

func setOmitted(env map[string]any, omitted []Omission) {
	meta, ok := env["_meta"].(map[string]any)
	if !ok {
		meta = map[string]any{}
		env["_meta"] = meta
	}
	if len(omitted) == 0 {
		delete(meta, "omitted")
		return
	}
	meta["omitted"] = omitted
}

func marshalIndent(v any) string {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}

// budgetTokens is the token budget of a result whose serialization is data:
// --max-result-chars converted at the result's own characters-per-token
// ratio under est. The shed threshold is therefore about --max-result-chars
// characters whether est is tiktoken's cl100k_base (when cached) or the
// 4-characters-per-token fallback, so results do not depend on the machine's
// tiktoken cache, while fit is still measured with the shared estimator
// (REQ-405).
func budgetTokens(maxChars int, data string, est func(string) int) int {
	n := len([]rune(data))
	t := est(data)
	if n == 0 || t == 0 {
		return maxChars / tokens.FallbackRatio
	}
	return int(float64(maxChars) * float64(t) / float64(n))
}

// budgetResult serializes an intelligence envelope within the response budget,
// shedding whole items (with retry arguments) instead of truncating text.
// Legacy authority and Reference tools keep jsonResult (REQ-406).
func (s *Server) budgetResult(spec intelligence.ToolSpec, args map[string]any, env intelligence.ToolEnvelope) (*mcp.CallToolResult, error) {
	text, err := budgetEnvelopeChars(env, spec, args, s.maxResultChars, s.estimator.Count)
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText(text), nil
}

// budgetEnvelopeChars budgets env to maxChars characters, measured in est's
// tokens at the result's own ratio.
func budgetEnvelopeChars(env any, spec intelligence.ToolSpec, args map[string]any, maxChars int, est func(string) int) (string, error) {
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return "", err
	}
	return budgetEnvelope(env, spec, args, budgetTokens(maxChars, string(data), est), est)
}

// budgetEnvelope is budgetResult without the server, for tests.
func budgetEnvelope(env any, spec intelligence.ToolSpec, args map[string]any, budget int, est func(string) int) (string, error) {
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return "", err
	}
	if est(string(data)) <= budget {
		return string(data), nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return "", err
	}
	shed, _ := Shed(obj, spec.ShedOrder, budget, est, retryArgs(args))
	out, err := json.MarshalIndent(shed, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// retryArgs returns the original arguments advanced past the kept entries.
func retryArgs(args map[string]any) RetryFunc {
	base := 0
	if n, ok := args["offset"].(float64); ok && n > 0 {
		base = int(n)
	}
	return func(path string, kept, removed int) map[string]any {
		out := make(map[string]any, len(args)+2)
		for k, v := range args {
			out[k] = v
		}
		out["offset"] = base + kept
		out["limit"] = removed
		out["shed_class"] = path
		return out
	}
}
