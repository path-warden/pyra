package intelligence

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/chasedputnam/pyra/internal/statepath"
)

// CodeIndexTooOld is the error code of a tool call that `pyra serve
// --max-index-age` refuses (OKF-GRGF6NN9NVWE REQ-1102, design 3.10).
const CodeIndexTooOld = "index_too_old"

// IndexFreshness is how the index of a repository compares with its working
// tree. ToolMeta reports the same fields.
type IndexFreshness struct {
	IndexedRevision string `json:"indexed_revision"`
	LiveHead        string `json:"live_head"`
	Stale           bool   `json:"stale"`
	IndexAgeSeconds int64  `json:"index_age_seconds"`
}

// IndexTooOldError refuses a tool call because the index is missing, does not
// match the working tree, or is older than the server's limit.
type IndexTooOldError struct {
	Message       string
	MaxAgeSeconds int64
	Freshness     IndexFreshness
}

func (e *IndexTooOldError) Error() string { return CodeIndexTooOld + ": " + e.Message }

// Body is the JSON body of the error result that reports e.
func (e *IndexTooOldError) Body() any {
	type detail struct {
		Code               string `json:"code"`
		Message            string `json:"message"`
		MaxIndexAgeSeconds int64  `json:"max_index_age_seconds"`
	}
	return struct {
		Error detail         `json:"error"`
		Meta  IndexFreshness `json:"_meta"`
	}{detail{CodeIndexTooOld, e.Message, e.MaxAgeSeconds}, e.Freshness}
}

// indexFreshness reads the freshness of the index of repo at root, and
// whether an index is available. The index's age is the age of its manifest,
// which every publication rewrites.
func indexFreshness(ctx context.Context, repo Repository, root string) (IndexFreshness, bool) {
	var f IndexFreshness
	available := false
	if st, err := repo.Status(ctx, StatusRequest{Operation: OperationStatus}); err == nil && st.Available {
		f.IndexedRevision = st.Revision
		f.Stale = st.Freshness == FreshnessStale
		available = true
	}
	f.LiveHead = liveHead(root)
	if fi, err := os.Stat(statepath.Intelligence(root, "manifest.json")); err == nil {
		if age := int64(time.Since(fi.ModTime()).Seconds()); age > 0 {
			f.IndexAgeSeconds = age
		}
	}
	return f, available
}

// CheckIndexAge returns an *IndexTooOldError when maxAge is positive and the
// index of repo at root is missing, was built from another revision than the
// working tree, or is more than maxAge seconds old (REQ-1102). A refusal
// covers every intelligence tool, whether or not it reads the index, so a
// server under the limit answers only while its index is current. With maxAge
// zero it checks nothing and returns nil.
func CheckIndexAge(ctx context.Context, repo Repository, root string, maxAge int64) error {
	_, err := checkIndexAge(ctx, repo, root, maxAge)
	return err
}

func checkIndexAge(ctx context.Context, repo Repository, root string, maxAge int64) (IndexFreshness, error) {
	if maxAge <= 0 {
		return IndexFreshness{}, nil
	}
	f, available := indexFreshness(ctx, repo, root)
	var msg string
	switch {
	case !available:
		msg = "there is no index; run `pyra intel init`"
	case f.Stale:
		msg = fmt.Sprintf("the index was built from %s, which is not the working tree; run `pyra intel update`", f.IndexedRevision)
	case f.IndexAgeSeconds > maxAge:
		msg = fmt.Sprintf("the index is %d seconds old, more than --max-index-age %d; run `pyra intel update`", f.IndexAgeSeconds, maxAge)
	default:
		return f, nil
	}
	return f, &IndexTooOldError{Message: msg, MaxAgeSeconds: maxAge, Freshness: f}
}
