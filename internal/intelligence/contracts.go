// Package intelligence defines the stable boundary for repository intelligence.
//
// The package deliberately contains only standard-library types. Implementations
// may live in separate packages, but must not make the authority path depend on
// this package.
package intelligence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/statepath"
)

// Operation is the tagged operation requested from a Repository.
type Operation string

const (
	OperationRefresh Operation = "refresh"
	OperationQuery   Operation = "query"
	OperationMutate  Operation = "mutate"
	OperationStatus  Operation = "status"

	// Short aliases keep call sites readable while the wire values remain fixed.
	OpRefresh = OperationRefresh
	OpQuery   = OperationQuery
	OpMutate  = OperationMutate
	OpStatus  = OperationStatus
)

// AuthorityLabel identifies the trust class of an observation.
type AuthorityLabel string

const (
	AuthorityAcceptedCanon AuthorityLabel = "accepted_canon"
	AuthorityReference     AuthorityLabel = "reference"
	AuthorityInferred      AuthorityLabel = "inferred"
	AuthorityGenerated     AuthorityLabel = "generated"
	AuthorityUnverified    AuthorityLabel = "unverified"

	AuthorityCanon    = AuthorityAcceptedCanon
	AuthorityAccepted = AuthorityAcceptedCanon
)

// Freshness describes whether an observation still agrees with the working tree.
type Freshness string

const (
	FreshnessFresh       Freshness = "fresh"
	FreshnessCurrent     Freshness = "current"
	FreshnessStale       Freshness = "stale"
	FreshnessUnknown     Freshness = "unknown"
	FreshnessUnavailable Freshness = "unavailable"
)

// EvidenceKind describes how evidence was obtained.
type EvidenceKind string

const (
	EvidenceExact      EvidenceKind = "exact"
	EvidenceFuzzy      EvidenceKind = "fuzzy"
	EvidenceStructural EvidenceKind = "structural"
	EvidenceMeasured   EvidenceKind = "measured"
	EvidenceInferred   EvidenceKind = "inferred"
	EvidenceUnverified EvidenceKind = "unverified"
)

// Evidence is a citation supporting an intelligence result.
type Evidence struct {
	ID         string         `json:"id,omitempty"`
	Kind       EvidenceKind   `json:"kind"`
	Authority  AuthorityLabel `json:"authority"`
	Freshness  Freshness      `json:"freshness"`
	Repository string         `json:"repository,omitempty"`
	Path       string         `json:"path,omitempty"`
	Symbol     string         `json:"symbol,omitempty"`
	Revision   string         `json:"revision,omitempty"`
	StartLine  int            `json:"start_line,omitempty"`
	EndLine    int            `json:"end_line,omitempty"`
	Quote      string         `json:"quote,omitempty"`
}

// Provenance records where a result came from and how it was produced.
type Provenance struct {
	Source    string         `json:"source,omitempty"`
	Provider  string         `json:"provider,omitempty"`
	Model     string         `json:"model,omitempty"`
	Revision  string         `json:"revision,omitempty"`
	Authority AuthorityLabel `json:"authority"`
	Freshness Freshness      `json:"freshness"`
	Evidence  []Evidence     `json:"evidence,omitempty"`
}

// Page requests bounded, deterministic pagination.
type Page struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// PageInfo describes the page returned by an operation.
type PageInfo struct {
	NextCursor string `json:"next_cursor,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Returned   int    `json:"returned"`
	Total      int    `json:"total,omitempty"`
	HasMore    bool   `json:"has_more"`
}

// Limits bounds resource use for an operation.
type Limits struct {
	MaxResults int `json:"max_results,omitempty"`
	MaxBytes   int `json:"max_bytes,omitempty"`
	MaxDepth   int `json:"max_depth,omitempty"`
	TimeoutMS  int `json:"timeout_ms,omitempty"`
}

// Repository is the deep, narrow seam implemented by intelligence backends.
type Repository interface {
	Refresh(context.Context, RefreshRequest) (RefreshResult, error)
	Query(context.Context, QueryRequest) (QueryResult, error)
	Mutate(context.Context, MutateRequest) (MutateResult, error)
	Status(context.Context, StatusRequest) (StatusResult, error)
}

type RefreshRequest struct {
	Operation Operation `json:"operation"`
	Root      string    `json:"root,omitempty"`
	Revision  string    `json:"revision,omitempty"`
	Paths     []string  `json:"paths,omitempty"`
	Full      bool      `json:"full,omitempty"`
	Limits    Limits    `json:"limits,omitempty"`
}

type RefreshResult struct {
	Operation  Operation  `json:"operation"`
	Revision   string     `json:"revision,omitempty"`
	Updated    int        `json:"updated"`
	Skipped    int        `json:"skipped"`
	Warnings   []string   `json:"warnings,omitempty"`
	Provenance Provenance `json:"provenance"`
}

type QueryRequest struct {
	Operation Operation `json:"operation"`
	Mode      string    `json:"mode,omitempty"`
	Text      string    `json:"text,omitempty"`
	Targets   []string  `json:"targets,omitempty"`
	// Selector chooses the change for change-risk modes; nil parses Text with
	// the `pyra risk` argument syntax.
	Selector *ChangeSelector `json:"selector,omitempty"`
	// From and To name the endpoints of a dependency-path query; empty values
	// fall back to the first two fields of Text.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// MinConfidence is the edge-confidence floor for graph traversals
	// (blast radius, dependency path, flows); nil applies the default.
	MinConfidence *float64 `json:"min_confidence,omitempty"`
	Page          Page     `json:"page,omitempty"`
	Limits        Limits   `json:"limits,omitempty"`
}

type QueryResult struct {
	Operation Operation   `json:"operation"`
	Items     []QueryItem `json:"items,omitempty"`
	// Data carries the structured engine result for analyzer-backed modes
	// (change risk, target risk, blast radius, dependency path, flows).
	Data       json.RawMessage `json:"data,omitempty"`
	Page       PageInfo        `json:"page"`
	Provenance Provenance      `json:"provenance"`
	Warnings   []string        `json:"warnings,omitempty"`
}

type QueryItem struct {
	ID      string  `json:"id"`
	Title   string  `json:"title,omitempty"`
	Summary string  `json:"summary,omitempty"`
	Score   float64 `json:"score,omitempty"`
	Path    string  `json:"path,omitempty"`
	Symbol  string  `json:"symbol,omitempty"`
	// Repository names the originating repository; workspace-capable tools
	// always set it (OKF-9S2QKMXCJ897 REQ-503).
	Repository string         `json:"repository,omitempty"`
	Authority  AuthorityLabel `json:"authority"`
	Freshness  Freshness      `json:"freshness"`
	Evidence   []Evidence     `json:"evidence,omitempty"`
}

type MutateRequest struct {
	Operation Operation       `json:"operation"`
	Action    string          `json:"action"`
	Target    string          `json:"target,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Limits    Limits          `json:"limits,omitempty"`
}

type MutateResult struct {
	Operation  Operation  `json:"operation"`
	Action     string     `json:"action"`
	Changed    bool       `json:"changed"`
	ID         string     `json:"id,omitempty"`
	Warnings   []string   `json:"warnings,omitempty"`
	Provenance Provenance `json:"provenance"`
}

type StatusRequest struct {
	Operation Operation `json:"operation"`
	Detail    bool      `json:"detail,omitempty"`
}

type StatusResult struct {
	Operation  Operation  `json:"operation"`
	Available  bool       `json:"available"`
	Revision   string     `json:"revision,omitempty"`
	Freshness  Freshness  `json:"freshness"`
	Counts     Counts     `json:"counts"`
	Providers  []string   `json:"providers,omitempty"`
	Provenance Provenance `json:"provenance"`
	Warnings   []string   `json:"warnings,omitempty"`
	// Languages reports each source language present with its coverage tier
	// and file count; set when Detail is requested (OKF-N3GWW3KZRC56 REQ-504).
	Languages []codeintel.LanguageCoverage `json:"languages,omitempty"`
	// Diagnostics lists problems in the manifests import resolution reads
	// (tsconfig, package.json workspaces, go.mod, compile_commands.json).
	Diagnostics []string `json:"diagnostics,omitempty"`
}

type Counts struct {
	Files    int `json:"files"`
	Symbols  int `json:"symbols"`
	Pages    int `json:"pages"`
	Findings int `json:"findings"`
}

var (
	ErrUnavailable    = errors.New("intelligence unavailable")
	ErrStale          = errors.New("intelligence state is stale")
	ErrCorrupt        = errors.New("intelligence state is corrupt")
	ErrLocked         = errors.New("intelligence state is locked")
	ErrInvalidRequest = errors.New("invalid intelligence request")
)

// Error reports a stable machine-readable intelligence failure.
type Error struct {
	Code    string    `json:"code"`
	Message string    `json:"message"`
	Op      Operation `json:"operation,omitempty"`
	Cause   error     `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		if errors.Is(e.Cause, statepath.ErrReadOnly) {
			// Name the refused write (OKF-GRGF6NN9NVWE REQ-703).
			return e.Message + ": " + e.Cause.Error()
		}
		return e.Message
	}
	return e.Code
}
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && e != nil && other != nil && e.Code == other.Code
}
func (e *Error) MarshalJSON() ([]byte, error) {
	type wire Error
	return json.Marshal((*wire)(e))
}

func NewError(code string, op Operation, cause error, format string, args ...any) *Error {
	return &Error{Code: code, Op: op, Cause: cause, Message: fmt.Sprintf(format, args...)}
}
