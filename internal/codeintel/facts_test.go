package codeintel

import (
	"reflect"
	"strings"
	"testing"
)

// TestFactsEntriesEqualMap: the graph is built from Facts, so its entries must
// be exactly Map's (OKF-N3GWW3KZRC56 REQ-305).
func TestFactsEntriesEqualMap(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go":  "package a\n\nfunc A() { B(); C() }\n\nfunc B() {}\n",
		"b.py":  "class K:\n    def m(self):\n        self.n()\n\n    def n(self):\n        pass\n",
		"c.ts":  "export class Q { run() { return helper(); } }\nfunction helper() { return 1; }\n",
		"d.txt": "not code\n",
	})
	o := NewOps(nil, root)
	maps, err := o.Map("", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := o.Facts("")
	if err != nil {
		t.Fatal(err)
	}
	var fromFacts []FileMap
	for _, f := range facts {
		if len(f.Entries) > 0 {
			fromFacts = append(fromFacts, FileMap{File: f.File, Entries: f.Entries})
		}
		if len(f.Defs) != len(f.Entries) {
			t.Fatalf("%s: %d defs for %d entries", f.File, len(f.Defs), len(f.Entries))
		}
	}
	if !reflect.DeepEqual(maps, fromFacts) {
		t.Fatalf("Facts entries differ from Map:\n map   %+v\n facts %+v", maps, fromFacts)
	}
}

// TestFactsFaultFallsBack: a failure extracting one file's resolution inputs
// is recovered into a diagnostic; its entries are kept (REQ-209).
func TestFactsFaultFallsBack(t *testing.T) {
	factsFaultHook = func(file string) {
		if file == "bad.py" {
			panic("boom")
		}
	}
	defer func() { factsFaultHook = nil }()
	root := writeTree(t, map[string]string{
		"bad.py":  "from x import y\n\n\ndef f():\n    return y()\n",
		"good.py": "from x import y\n\n\ndef g():\n    return y()\n",
	})
	facts, err := NewOps(nil, root).Facts("")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range facts {
		switch f.File {
		case "bad.py":
			if !strings.Contains(f.Diagnostic, "boom") || len(f.Imports) != 0 || len(f.Entries) != 1 {
				t.Errorf("bad.py facts = %+v", f)
			}
		case "good.py":
			if f.Diagnostic != "" || len(f.Imports) != 1 {
				t.Errorf("good.py facts = %+v", f)
			}
		}
	}
}

// TestReceiverAndTypeFacts spot-checks the receiver and type inputs per
// language.
func TestReceiverAndTypeFacts(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go":   "package a\n\nfunc (s *Server) Run(t *testing.T) { x := New(); x.Go(); s.store.Get() }\n",
		"b.py":   "class K:\n    def __init__(self, repo: Repo):\n        self.repo = repo\n\n    def m(self):\n        self.repo.save()\n",
		"c.java": "class C { private Repo repo; void m() { Repo r = new Repo(); r.save(); this.repo.save(); } }\n",
	})
	facts, err := NewOps(nil, root).Facts("")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, f := range facts {
		for _, d := range f.Defs {
			for _, s := range d.Sites {
				if s.Receiver != "" {
					got[f.File+" recv"] = append(got[f.File+" recv"], s.Receiver+"."+s.Name)
				}
			}
			if d.Owner != "" {
				got[f.File+" owner"] = append(got[f.File+" owner"], d.Name+":"+d.Owner)
			}
		}
		for _, b := range f.Types {
			v := b.Var + "=" + b.Type + b.Call + b.Alias
			if b.Qualifier != "" {
				v += "@" + b.Qualifier
			}
			if b.Field {
				v = b.Container + "." + v
			}
			got[f.File+" types"] = append(got[f.File+" types"], v)
		}
	}
	want := map[string][]string{
		"a.go recv":    {"x.Go", "s.store.Get"},
		"a.go owner":   {"Run:Server"},
		"a.go types":   {"s=Server", "t=T@testing", "x=New"},
		"b.py recv":    {"self.repo.save"},
		"b.py owner":   {"__init__:K", "m:K"},
		"b.py types":   {"repo=Repo", "K.repo=repo"},
		"c.java recv":  {"r.save", "this.repo.save"},
		"c.java owner": {"m:C"},
		"c.java types": {"C.repo=Repo", "r=Repo", "r=Repo"},
	}
	for k, w := range want {
		if !reflect.DeepEqual(got[k], w) {
			t.Errorf("%s = %q, want %q", k, got[k], w)
		}
	}
}
