// Package knowledge builds deterministic, trust-labelled repository knowledge pages.
package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

type PageKind string

const (
	PageOverview     PageKind = "overview"
	PageArchitecture PageKind = "architecture"
	PageModules      PageKind = "modules"
	PageEntryPoints  PageKind = "entry_points"
	PageDependencies PageKind = "dependencies"
	PageOwnership    PageKind = "ownership"
	PageHealth       PageKind = "health"
	PageRisks        PageKind = "risks"
	PageDecisions    PageKind = "decisions"
	PageSubsystem    PageKind = "subsystem"
)

type Fact struct {
	ID        string                      `json:"id"`
	Text      string                      `json:"text"`
	Value     string                      `json:"value,omitempty"`
	Authority intelligence.AuthorityLabel `json:"authority"`
	Freshness intelligence.Freshness      `json:"freshness"`
	Evidence  []intelligence.Evidence     `json:"evidence,omitempty"`
}
type Page struct {
	ID          string                  `json:"id"`
	Kind        PageKind                `json:"kind"`
	Title       string                  `json:"title"`
	Subsystem   string                  `json:"subsystem,omitempty"`
	Facts       []Fact                  `json:"facts"`
	Provenance  intelligence.Provenance `json:"provenance"`
	Invalidated bool                    `json:"invalidated,omitempty"`
}
type SavedItem struct {
	ID     string `json:"id"`
	PageID string `json:"page_id"`
	Label  string `json:"label,omitempty"`
	Note   string `json:"note,omitempty"`
}
type Model struct {
	Pages       []Page       `json:"pages"`
	Revision    string       `json:"revision,omitempty"`
	Saved       []SavedItem  `json:"saved,omitempty"`
	Corrections []Correction `json:"corrections,omitempty"`
}

type GenerateOptions struct {
	Revision   string
	Root       string
	Subsystems []string
	Facts      map[PageKind][]Fact
	Provenance intelligence.Provenance
}

// Generate constructs pages in fixed kind order. Inputs are copied and normalized.
func Generate(o GenerateOptions) Model {
	kinds := []PageKind{PageOverview, PageArchitecture, PageModules, PageEntryPoints, PageDependencies, PageOwnership, PageHealth, PageRisks, PageDecisions}
	m := Model{Revision: o.Revision}
	for _, k := range kinds {
		p := Page{ID: string(k), Kind: k, Title: title(k), Facts: normalizeFacts(o.Facts[k]), Provenance: o.Provenance}
		m.Pages = append(m.Pages, p)
	}
	subs := append([]string{}, o.Subsystems...)
	sort.Strings(subs)
	for _, s := range subs {
		facts := o.Facts[PageSubsystem+PageKind("/")+PageKind(s)]
		if facts == nil {
			facts = o.Facts[PageSubsystem+PageKind(":")+PageKind(s)]
		}
		facts = normalizeFacts(facts)
		m.Pages = append(m.Pages, Page{ID: "subsystem/" + s, Kind: PageSubsystem, Subsystem: s, Title: s + " subsystem", Facts: facts, Provenance: o.Provenance})
	}
	return m
}
func title(k PageKind) string {
	switch k {
	case PageEntryPoints:
		return "Entry points"
	case PageDependencies:
		return "Dependencies"
	}
	s := strings.ReplaceAll(string(k), "_", " ")
	return cases.Title(language.English).String(s)
}

// PageKind is retained as a small compatibility helper for callers constructing dynamic kinds.
func PageKindOf(s string) PageKind { return PageKind(s) }

// GenerateFromRepository builds the complete deterministic page set from the
// shared repository contract. It never reads or mutates Canon authority.
func GenerateFromRepository(ctx context.Context, root string, repository intelligence.Repository) (Model, error) {
	if repository == nil {
		return Model{}, errors.New("knowledge: repository is required")
	}
	modes := []struct {
		kind PageKind
		mode string
	}{
		{PageOverview, "overview"}, {PageArchitecture, "architecture"}, {PageModules, "search"},
		{PageEntryPoints, "execution_flows"}, {PageDependencies, "architecture"}, {PageOwnership, "search"},
		{PageHealth, "health"}, {PageRisks, "risk"}, {PageDecisions, "decision_evidence"},
	}
	facts := make(map[PageKind][]Fact, len(modes))
	var provenance intelligence.Provenance
	for _, entry := range modes {
		result, err := repository.Query(ctx, intelligence.QueryRequest{Operation: intelligence.OperationQuery, Mode: entry.mode, Page: intelligence.Page{Limit: 500}})
		if err != nil {
			return Model{}, err
		}
		pageFacts := make([]Fact, 0, len(result.Items))
		for _, item := range result.Items {
			text := item.Summary
			if text == "" {
				text = item.Title
			}
			if text == "" {
				text = item.ID
			}
			pageFacts = append(pageFacts, Fact{ID: item.ID, Text: text, Authority: item.Authority, Freshness: item.Freshness, Evidence: item.Evidence})
		}
		facts[entry.kind] = pageFacts
		if provenance.Authority == "" {
			provenance = result.Provenance
		}
	}
	status, err := repository.Status(ctx, intelligence.StatusRequest{Operation: intelligence.OperationStatus})
	if err != nil {
		return Model{}, err
	}
	return Generate(GenerateOptions{Revision: status.Revision, Root: root, Facts: facts, Provenance: provenance}), nil
}
func normalizeFacts(in []Fact) []Fact {
	out := append([]Fact{}, in...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Text < out[j].Text
	})
	return out
}

// Invalidate marks only pages affected by changed repository paths.
func (m *Model) Invalidate(paths []string) {
	if m == nil {
		return
	}
	changed := map[string]bool{}
	for _, p := range paths {
		changed[p] = true
	}
	for i := range m.Pages {
		hit := len(paths) == 0
		for _, f := range m.Pages[i].Facts {
			for p := range changed {
				for _, e := range f.Evidence {
					if e.Path == p {
						hit = true
					}
				}
			}
		}
		m.Pages[i].Invalidated = hit
	}
}
func (m *Model) Save(item SavedItem) error {
	if m == nil || item.ID == "" || item.PageID == "" {
		return fmt.Errorf("invalid saved item")
	}
	for _, x := range m.Saved {
		if x.ID == item.ID {
			return fmt.Errorf("saved item already exists")
		}
	}
	m.Saved = append(m.Saved, item)
	sort.Slice(m.Saved, func(i, j int) bool { return m.Saved[i].ID < m.Saved[j].ID })
	return nil
}
func (m *Model) Unsave(id string) bool {
	if m == nil {
		return false
	}
	for i, x := range m.Saved {
		if x.ID == id {
			m.Saved = append(m.Saved[:i], m.Saved[i+1:]...)
			return true
		}
	}
	return false
}
func (m Model) SavedItem(id string) *SavedItem {
	for i := range m.Saved {
		if m.Saved[i].ID == id {
			return &m.Saved[i]
		}
	}
	return nil
}
func (m Model) Page(kind PageKind) *Page {
	for i := range m.Pages {
		if m.Pages[i].Kind == kind {
			return &m.Pages[i]
		}
	}
	return nil
}

type Style string

const (
	StyleCompact  Style = "compact"
	StyleDetailed Style = "detailed"
)

type RenderOptions struct {
	Style      Style
	Format     string
	EscapeHTML bool
}

func Render(p Page, o RenderOptions) (string, error) {
	if o.Style == "" {
		o.Style = StyleDetailed
	}
	switch strings.ToLower(o.Format) {
	case "", "markdown", "md":
		return renderMarkdown(p, o), nil
	case "json":
		b, e := json.Marshal(p)
		return string(b), e
	case "structurizr", "dsl":
		return renderStructurizr(p, o), nil
	default:
		return "", fmt.Errorf("unsupported format %q", o.Format)
	}
}
func renderMarkdown(p Page, o RenderOptions) string {
	var b strings.Builder
	b.WriteString("# " + p.Title + "\n\n")
	for _, f := range p.Facts {
		text := f.Text
		if o.EscapeHTML {
			text = html.EscapeString(text)
		}
		b.WriteString("- " + text)
		if o.Style == StyleDetailed {
			b.WriteString(" [" + string(f.Authority) + ", " + string(f.Freshness) + "]")
		}
		b.WriteByte('\n')
	}
	return b.String()
}
func renderStructurizr(p Page, o RenderOptions) string {
	var b strings.Builder
	name := strings.ReplaceAll(p.ID, "/", "_")
	b.WriteString("workspace \"" + escapeDSL(name) + "\" {\n  model {\n    " + escapeDSL(name) + " = softwareSystem \"" + escapeDSL(p.Title) + "\"\n")
	for _, f := range p.Facts {
		b.WriteString("    // " + escapeDSL(f.Text) + "\n")
	}
	b.WriteString("  }\n}\n")
	return b.String()
}
func escapeDSL(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "\"", "\\\"")
}

func Fingerprint(f Fact) string {
	h := sha256.New()
	h.Write([]byte(f.ID + "\x00" + f.Text + "\x00" + f.Value))
	for _, e := range f.Evidence {
		h.Write([]byte("\x00" + e.ID + "\x00" + e.Path + "\x00" + e.Symbol + "\x00" + string(e.Authority) + "\x00" + string(e.Freshness)))
	}
	return hex.EncodeToString(h.Sum(nil))
}
func EvidenceFingerprint(f Fact) string {
	h := sha256.New()
	for _, e := range f.Evidence {
		h.Write([]byte(e.ID + "\x00" + e.Path + "\x00" + e.Symbol + "\x00" + string(e.Authority) + "\x00" + string(e.Freshness)))
	}
	return hex.EncodeToString(h.Sum(nil))
}

type Correction struct {
	PageID              string `json:"page_id"`
	FactID              string `json:"fact_id"`
	EvidenceFingerprint string `json:"evidence_fingerprint"`
	Text                string `json:"text"`
}

var ErrCorrectionConflict = errors.New("correction conflicts with current fact")

func (m *Model) ApplyCorrection(c Correction) error {
	for i := range m.Pages {
		if m.Pages[i].ID != c.PageID {
			continue
		}
		for j := range m.Pages[i].Facts {
			f := &m.Pages[i].Facts[j]
			if f.ID != c.FactID {
				continue
			}
			if f.Text == c.Text {
				return nil
			}
			if c.EvidenceFingerprint != "" && c.EvidenceFingerprint != Fingerprint(*f) && c.EvidenceFingerprint != EvidenceFingerprint(*f) {
				return ErrCorrectionConflict
			}
			f.Text = c.Text
			return nil
		}
	}
	return fmt.Errorf("fact not found")
}

// CarryForward keeps user-owned state from prev across a regeneration: saved
// items and every correction record (OKF-1S8PK4X03JRA REQ-406). Corrections are
// reapplied to the regenerated facts. A correction whose evidence no longer
// matches stays recorded but is not applied.
func (m *Model) CarryForward(prev Model) {
	m.Saved = append([]SavedItem(nil), prev.Saved...)
	m.Corrections = append([]Correction(nil), prev.Corrections...)
	m.reapplyCorrections()
}

func (m *Model) reapplyCorrections() {
	for _, c := range m.Corrections {
		_ = m.ApplyCorrection(c)
	}
}
