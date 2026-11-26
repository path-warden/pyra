package refactor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/patchcheck"
)

// patchLangs are the languages whose delegation rewrite is implemented.
var patchLangs = map[string]bool{"go": true, "python": true, "javascript": true, "typescript": true, "tsx": true}

// topLevelParents are the node kinds whose function children are free
// (top-level) functions.
var topLevelParents = map[string]bool{"source_file": true, "module": true, "program": true, "export_statement": true}

// minDuplicateBodyLines skips trivial duplicate bodies (`return nil`).
const minDuplicateBodyLines = 3

type fnRef struct {
	name string
	line int // name line
	span Span
}

// duplicate is a group of free functions in one file with identical
// parameters, results, and bodies: the mechanical Extract Helper case.
type duplicate struct {
	file, lang string
	first      fnRef
	dups       []fnRef
	args       []string
	reason     string // why no patch is possible, when args are not plain
}

func (d *duplicate) patchable() (bool, string) {
	if !patchLangs[d.lang] {
		return false, "the delegation rewrite is implemented for Go, Python, JavaScript, and TypeScript only"
	}
	if d.reason != "" {
		return false, d.reason
	}
	return true, ""
}

// duplicateFunctions finds identical free functions per file.
func duplicateFunctions(in Inputs, files []string) []*duplicate {
	var out []*duplicate
	for _, file := range files {
		pf, err := in.Ops.Parse(file)
		if err != nil {
			continue
		}
		funcKinds := map[string]bool{}
		for _, k := range pf.Profile().FunctionKinds {
			funcKinds[k] = true
		}
		groups := map[string][]codeintel.Node{}
		var keys []string
		walkNodes(pf.Root(), func(n codeintel.Node) bool {
			if !funcKinds[n.Type()] {
				return true
			}
			if parent := n.Parent(); parent.IsZero() || !topLevelParents[parent.Type()] {
				return false
			}
			// Go methods sit directly under source_file but are called through
			// a receiver; delegating to a bare name would not compile.
			if !n.Field("receiver").IsZero() {
				return false
			}
			body := n.Field("body")
			if body.IsZero() || endLine(pf, body)-body.Line()+1 < minDuplicateBodyLines {
				return false
			}
			// Sync and async functions are never grouped: delegating between
			// them would change what the caller receives.
			key := fmt.Sprint(isAsync(n)) + "\x00" + n.Field("parameters").Text() + "\x00" + n.Field("result").Text() + "\x00" + n.Field("return_type").Text() + "\x00" + body.Text()
			if _, ok := groups[key]; !ok {
				keys = append(keys, key)
			}
			groups[key] = append(groups[key], n)
			return false
		})
		for _, k := range keys {
			fns := groups[k]
			if len(fns) < 2 {
				continue
			}
			d := &duplicate{file: file, lang: pf.Lang()}
			for i, fn := range fns {
				ref := fnRef{name: fn.Field("name").Text(), line: fn.Field("name").Line(), span: Span{File: file, Start: fn.Line(), End: endLine(pf, fn)}}
				if i == 0 {
					d.first = ref
				} else {
					d.dups = append(d.dups, ref)
				}
			}
			d.args, d.reason = callArgs(pf.Lang(), fns[0])
			if !fns[0].Field("type_parameters").IsZero() {
				d.reason = "generic functions are not rewritten"
			}
			if strings.Contains(fns[0].Field("body").Text(), "yield") {
				d.reason = "generator functions are not rewritten"
			}
			out = append(out, d)
		}
	}
	return out
}

// callArgs returns the arguments that forward every parameter, or a reason
// the parameters cannot be forwarded mechanically.
func callArgs(lang string, fn codeintel.Node) ([]string, string) {
	params := fn.Field("parameters")
	var args []string
	unsupported := func(kind string) ([]string, string) {
		return nil, fmt.Sprintf("parameter form %q is not forwarded mechanically", kind)
	}
	for _, p := range params.Children() {
		switch lang {
		case "go":
			switch p.Type() {
			case "parameter_declaration", "variadic_parameter_declaration":
				var names []string
				for _, c := range p.Children() {
					if c.Type() == "identifier" {
						names = append(names, c.Text())
					}
				}
				if len(names) == 0 {
					return nil, "unnamed parameters cannot be forwarded"
				}
				for _, nm := range names {
					if nm == "_" {
						return nil, "blank (_) parameters cannot be forwarded"
					}
					if p.Type() == "variadic_parameter_declaration" {
						nm += "..."
					}
					args = append(args, nm)
				}
			default:
				return unsupported(p.Type())
			}
		case "python":
			switch p.Type() {
			case "identifier":
				args = append(args, p.Text())
			case "typed_parameter":
				args = append(args, p.FirstChild("identifier").Text())
			case "default_parameter", "typed_default_parameter":
				args = append(args, p.Field("name").Text())
			default:
				return unsupported(p.Type())
			}
		default: // javascript, typescript, tsx
			switch p.Type() {
			case "identifier":
				args = append(args, p.Text())
			case "assignment_pattern":
				if l := p.Field("left"); l.Type() == "identifier" {
					args = append(args, l.Text())
				} else {
					return unsupported(p.Type())
				}
			case "rest_pattern":
				args = append(args, "..."+strings.TrimPrefix(p.Text(), "..."))
			case "required_parameter", "optional_parameter":
				pat := p.Field("pattern")
				switch pat.Type() {
				case "identifier":
					args = append(args, pat.Text())
				case "rest_pattern":
					args = append(args, "..."+strings.TrimPrefix(pat.Text(), "..."))
				default:
					return unsupported(pat.Type())
				}
			default:
				return unsupported(p.Type())
			}
		}
	}
	for _, a := range args {
		if a == "" || a == "..." {
			return nil, "a parameter name could not be read"
		}
	}
	return args, ""
}

// PatchResult is a reviewable, unapplied patch for a plan.
type PatchResult struct {
	PlanID         string `json:"plan_id"`
	PatchAvailable bool   `json:"patch_available"`
	Reason         string `json:"reason,omitempty"`
	Diff           string `json:"diff,omitempty"`
	Steps          []Step `json:"steps,omitempty"`
}

// Patch returns the verified diff for a plan, or the plan steps with
// patch_available false and a reason (OKF-GZQ0FA2VP32F REQ-301–REQ-304). It
// never modifies the working tree or the index.
func Patch(in Inputs, p Plan) PatchResult {
	res := PatchResult{PlanID: p.ID, Steps: p.Steps}
	if p.dup == nil {
		res.Reason = p.PatchReason
		return res
	}
	if ok, why := p.dup.patchable(); !ok {
		res.Reason = why
		return res
	}
	diff, err := delegationDiff(in, p.dup)
	if err == nil {
		err = patchcheck.Verify(in.Root, diff)
	}
	if err != nil {
		res.Reason = err.Error()
		return res
	}
	res.PatchAvailable, res.Diff, res.Steps = true, diff, nil
	return res
}

// delegationDiff rewrites each duplicate's body to call the first function.
func delegationDiff(in Inputs, d *duplicate) (string, error) {
	pf, err := in.Ops.Parse(d.file)
	if err != nil {
		return "", err
	}
	src := pf.Source()
	want := map[string]fnRef{}
	for _, x := range d.dups {
		want[fmt.Sprintf("%s@%d", x.name, x.line)] = x
	}
	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	walkNodes(pf.Root(), func(n codeintel.Node) bool {
		name := n.Field("name")
		body := n.Field("body")
		if name.IsZero() || body.IsZero() {
			return true
		}
		if _, ok := want[fmt.Sprintf("%s@%d", name.Text(), name.Line())]; !ok {
			return true
		}
		call := d.first.name + "(" + strings.Join(d.args, ", ") + ")"
		indent := lineIndent(src, n.StartByte())
		async := isAsync(n)
		var text string
		switch d.lang {
		case "go":
			stmt := call
			if strings.TrimSpace(n.Field("result").Text()) != "" {
				stmt = "return " + call
			}
			text = "{\n" + indent + "\t" + stmt + "\n" + indent + "}"
		case "python":
			if async {
				call = "await " + call
			}
			text = "return " + call
		default:
			text = "{\n" + indent + "  return " + call + ";\n" + indent + "}"
		}
		edits = append(edits, edit{body.StartByte(), body.EndByte(), text})
		return false
	})
	if len(edits) != len(d.dups) {
		return "", errors.New("the duplicate functions changed since the plan was computed")
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	out := string(src)
	for _, e := range edits {
		out = out[:e.start] + e.text + out[e.end:]
	}
	return patchcheck.UnifiedDiff(d.file, string(src), out), nil
}

// isAsync reports an async function definition (Python, JavaScript/TypeScript).
func isAsync(n codeintel.Node) bool {
	return strings.HasPrefix(strings.TrimSpace(n.Text()), "async")
}

func lineIndent(src []byte, off int) string {
	start := off
	for start > 0 && src[start-1] != '\n' {
		start--
	}
	end := start
	for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	return string(src[start:end])
}

// DeletePatch returns a verified diff deleting an unreferenced function
// (OKF-GZQ0FA2VP32F REQ-301): the symbol must be in the code graph with no
// incoming reference and not be an entry point.
func DeletePatch(in Inputs, symbolID string) PatchResult {
	res := PatchResult{PlanID: "proposal:" + symbolID}
	g := in.Graph
	if g == nil {
		res.Reason = "the code graph is unavailable"
		return res
	}
	n := g.Symbols[symbolID]
	if n == nil {
		res.Reason = "unknown symbol " + symbolID
		return res
	}
	if len(g.In[symbolID]) > 0 {
		res.Reason = fmt.Sprintf("%s is referenced by %d symbol(s)", n.Name, len(g.In[symbolID]))
		return res
	}
	for _, e := range g.Reachability().EntryPoints {
		if e == symbolID {
			res.Reason = n.Name + " is an entry point (exported or main)"
			return res
		}
	}
	_, _, line, _ := codeintel.ParseID(symbolID)
	span, why := definitionSpan(in, n.File, n.Name, line)
	if why != "" {
		res.Reason = why
		return res
	}
	data, err := os.ReadFile(filepath.Join(in.Root, filepath.FromSlash(n.File)))
	if err != nil {
		res.Reason = err.Error()
		return res
	}
	updated, err := patchcheck.DeleteLines(string(data), span.Start, span.End)
	if err == nil {
		res.Diff = patchcheck.UnifiedDiff(n.File, string(data), updated)
		err = patchcheck.Verify(in.Root, res.Diff)
	}
	if err != nil {
		res.Diff, res.Reason = "", err.Error()
		return res
	}
	res.PatchAvailable = true
	return res
}

// definitionSpan locates a deletable definition; see
// patchcheck.DeletableFunction.
func definitionSpan(in Inputs, file, name string, line int) (Span, string) {
	start, end, why := patchcheck.DeletableFunction(in.Ops, file, name, line)
	if why != "" {
		return Span{}, why
	}
	return Span{File: file, Start: start, End: end}, ""
}

// FindPlan returns the plan with id among plans.
func FindPlan(plans []Plan, id string) (Plan, bool) {
	for _, p := range plans {
		if p.ID == id {
			return p, true
		}
	}
	return Plan{}, false
}
