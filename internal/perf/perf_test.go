package perf

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/codegraph"
	"github.com/chasedputnam/pyra/internal/codeintel"
	"github.com/chasedputnam/pyra/internal/testkit"
)

// directFixtures seed every marker directly in each default language
// (OKF-GZQ0FA2VP32F REQ-101–REQ-105).
var directFixtures = map[string]string{
	"a.go": `package p

import (
	"net/http"
	"os"
	"os/exec"
	"regexp"
)

func f(paths []string) string {
	s := ""
	for _, p := range paths {
		os.ReadFile(p)
		http.Get(p)
		exec.Command("ls")
		db.Query("SELECT 1")
		regexp.MustCompile("a+")
		s += p
	}
	return s
}
`,
	"a.py": `import re, requests, subprocess


async def f(rows, cursor):
    s = ''
    for r in rows:
        open(r)
        requests.get(r)
        subprocess.run(["ls"])
        cursor.execute("SELECT 1")
        re.compile("a+")
        s += r
        await g(r)
    return s
`,
	"a.js": `async function f(xs, pool) {
  let s = '';
  for (const x of xs) {
    fs.readFileSync(x);
    await fetch(x);
    await pool.query('SELECT 1');
    new RegExp('a+');
    s += x;
  }
  xs.forEach(x => fs.writeFileSync(x, ''));
  return s;
}
`,
	"a.ts": `export async function f(xs: string[]) {
  for (const x of xs) {
    await prisma.user.findMany();
  }
}
`,
	"A.java": `class A {
  String f(java.util.List<String> xs, java.sql.Statement stmt) throws Exception {
    String s = "";
    for (String x : xs) {
      Files.readAllLines(null);
      stmt.executeQuery("SELECT 1");
      Pattern.compile("a+");
      new ProcessBuilder(x);
      s += x;
    }
    return s;
  }
}
`,
	"a.kt": `fun f(xs: List<String>): String {
    var s = ""
    for (x in xs) {
        File(x).readText()
        Regex("a+")
        s += x
    }
    xs.forEach { File(it).readText() }
    return s
}
`,
	"a.rs": `async fn f(xs: Vec<String>) {
    for x in xs {
        std::fs::read(&x);
        Regex::new("a+");
        g(&x).await;
    }
}
`,
	"a.c": `void f(int n) {
  for (int i = 0; i < n; i++) {
    fopen("x", "r");
    system("ls");
    sqlite3_exec(0, "SELECT 1", 0, 0, 0);
  }
}
`,
	"a.cpp": `void f(std::vector<int> v) {
  for (auto x : v) {
    std::ifstream in("a");
    std::regex r("a+");
  }
}
`,
}

func writeTree(t *testing.T, files map[string]string) (string, *codeintel.Ops) {
	t.Helper()
	root := t.TempDir()
	testkit.WriteTree(t, root, files)
	return root, codeintel.NewOps(nil, root)
}

func summarize(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		s := fmt.Sprintf("%s@%d %s %s/%s", f.Marker, f.Line, f.Callee, f.Actionability, f.Magnitude)
		if len(f.Chain) > 0 {
			var names []string
			for _, id := range f.Chain {
				_, n, _, _ := codeintel.ParseID(id)
				names = append(names, n)
			}
			s += " via " + strings.Join(names, ">")
		}
		out = append(out, s)
	}
	return out
}

func TestDirectMarkersPerLanguage(t *testing.T) {
	testkit.WithNoNetwork(t)
	_, ops := writeTree(t, directFixtures)
	a := New(ops, nil)
	want := map[string][]string{
		"a.go": {
			"io_in_loop@13 os.ReadFile expected/grows_with_data",
			"io_in_loop@14 http.Get actionable/grows_with_data",
			"io_in_loop@15 exec.Command expected/grows_with_data",
			"query_in_loop@16 db.Query actionable/grows_with_data",
			"regex_compile_in_loop@17 regexp.MustCompile actionable/grows_with_data",
			"string_concat_in_loop@18 += actionable/grows_with_data",
		},
		"a.py": {
			"io_in_loop@7 open expected/grows_with_data",
			"io_in_loop@8 requests.get actionable/grows_with_data",
			"io_in_loop@9 subprocess.run expected/grows_with_data",
			"query_in_loop@10 cursor.execute actionable/grows_with_data",
			"regex_compile_in_loop@11 re.compile actionable/grows_with_data",
			"string_concat_in_loop@12 += actionable/grows_with_data",
			"sequential_await_in_loop@13 await actionable/grows_with_data",
		},
		"a.js": {
			"io_in_loop@4 fs.readFileSync expected/grows_with_data",
			"io_in_loop@5 fetch actionable/grows_with_data",
			"sequential_await_in_loop@5 await actionable/grows_with_data",
			"query_in_loop@6 pool.query actionable/grows_with_data",
			"sequential_await_in_loop@6 await actionable/grows_with_data",
			"regex_compile_in_loop@7 new RegExp actionable/grows_with_data",
			"string_concat_in_loop@8 += actionable/grows_with_data",
			"io_in_loop@10 fs.writeFileSync expected/grows_with_data",
		},
		"a.ts": {
			"query_in_loop@3 prisma.user.findMany actionable/grows_with_data",
			"sequential_await_in_loop@3 await actionable/grows_with_data",
		},
		"A.java": {
			"io_in_loop@5 Files.readAllLines expected/grows_with_data",
			"query_in_loop@6 stmt.executeQuery actionable/grows_with_data",
			"regex_compile_in_loop@7 Pattern.compile actionable/grows_with_data",
			"io_in_loop@8 new ProcessBuilder expected/grows_with_data",
			"string_concat_in_loop@9 += actionable/grows_with_data",
		},
		"a.kt": {
			"io_in_loop@4 File().readText expected/grows_with_data",
			"regex_compile_in_loop@5 Regex actionable/grows_with_data",
			"string_concat_in_loop@6 += actionable/grows_with_data",
			"io_in_loop@8 File().readText expected/grows_with_data",
		},
		"a.rs": {
			"io_in_loop@3 std::fs::read expected/grows_with_data",
			"regex_compile_in_loop@4 Regex::new actionable/grows_with_data",
			"sequential_await_in_loop@5 await actionable/grows_with_data",
		},
		"a.c": {
			"io_in_loop@3 fopen expected/grows_with_data",
			"io_in_loop@4 system expected/grows_with_data",
			"query_in_loop@5 sqlite3_exec actionable/grows_with_data",
		},
		"a.cpp": {
			"io_in_loop@3 new std::ifstream expected/grows_with_data",
			"regex_compile_in_loop@4 new std::regex actionable/grows_with_data",
		},
	}
	var names []string
	for n := range want {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		got := summarize(a.File(name))
		if strings.Join(got, "\n") != strings.Join(want[name], "\n") {
			t.Errorf("%s:\n got:\n  %s\nwant:\n  %s", name, strings.Join(got, "\n  "), strings.Join(want[name], "\n  "))
		}
		for _, f := range a.File(name) {
			if !strings.HasPrefix(f.Remediation, "advisory:") {
				t.Errorf("%s: remediation must be advisory: %q", name, f.Remediation)
			}
		}
	}
}

// chainFixture has loops calling helpers that reach a query one, two, three,
// and four hops away (REQ-106).
const chainFixture = `package p

func sink1() { db.Query("x") }

func hop2b() { db.Query("x") }
func hop2a() { hop2b() }

func hop3c() { db.Query("x") }
func hop3b() { hop3c() }
func hop3a() { hop3b() }

func hop4d() { db.Query("x") }
func hop4c() { hop4d() }
func hop4b() { hop4c() }
func hop4a() { hop4b() }

func Loops(ids []int) {
	for range ids {
		sink1()
		hop2a()
		hop3a()
		hop4a()
	}
}
`

func TestChainsThroughHelpers(t *testing.T) {
	testkit.WithNoNetwork(t)
	root, ops := writeTree(t, map[string]string{"c.go": chainFixture})
	g, err := codegraph.Build(ops, []string{root}, codegraph.Options{})
	if err != nil {
		t.Fatal(err)
	}
	a := New(ops, g)
	a.Prepare([]string{"c.go"})
	var loopFindings []string
	for _, s := range summarize(a.File("c.go")) {
		loopFindings = append(loopFindings, s)
	}
	want := []string{
		"query_in_loop@19 sink1 actionable/grows_with_data via sink1",
		"query_in_loop@20 hop2a actionable/grows_with_data via hop2a>hop2b",
		"query_in_loop@21 hop3a actionable/grows_with_data via hop3a>hop3b>hop3c",
	}
	if strings.Join(loopFindings, "\n") != strings.Join(want, "\n") {
		t.Errorf("chains:\n got:\n  %s\nwant:\n  %s", strings.Join(loopFindings, "\n  "), strings.Join(want, "\n  "))
	}
	// Without the graph, only direct sinks are reported.
	if got := New(ops, nil).File("c.go"); len(got) != 0 {
		t.Errorf("no graph → no chain findings, got %v", summarize(got))
	}
}

func TestClassificationTable(t *testing.T) {
	params := map[string]bool{"rows": true, "s": true}
	cases := []struct {
		header string
		sink   Sink
		act    string
		mag    string
	}{
		{"for r in rows:", Sink{Kind: KindQuery, Batchable: true}, Actionable, GrowsWithData},
		{"for chunk in chunks(rows, 500):", Sink{Kind: KindQuery, Batchable: true}, Expected, GrowsWithData},
		{"for i in range(0, n, 100):", Sink{Kind: KindQuery, Batchable: true}, Expected, Unknown},
		{"for i := 0; i < 10; i++", Sink{Kind: KindNetwork, Batchable: true}, Actionable, Bounded},
		{"for i in range(10):", Sink{Kind: KindFS}, Expected, Bounded},
		{"for x in [1, 2, 3]:", Sink{Kind: KindSubprocess}, Expected, Bounded},
		{"for _, it := range s.items", Sink{Kind: KindQuery, Batchable: true}, Actionable, GrowsWithData},
		{"for row in cursor.fetchall():", Sink{Kind: KindRegex, Batchable: true}, Actionable, GrowsWithData},
		{"while (ok)", Sink{Kind: KindQuery}, Investigate, Unknown},
		{"for (const b of batches)", Sink{Kind: KindNetwork, Batchable: true}, Expected, Unknown},
		{"for x in xs.iter().step_by(64)", Sink{Kind: KindQuery, Batchable: true}, Expected, Unknown},
		// Review regressions: chunk words inside identifiers, C-style bounds.
		{"for url in homepage_urls:", Sink{Kind: KindNetwork, Batchable: true}, Actionable, Unknown},
		{"for (const p of webpages)", Sink{Kind: KindNetwork, Batchable: true}, Actionable, Unknown},
		{"for (const b of batchIds)", Sink{Kind: KindQuery, Batchable: true}, Expected, Unknown},
		{"for (int i = 0; i < 10; i++)", Sink{Kind: KindQuery, Batchable: true}, Actionable, Bounded},
	}
	for _, c := range cases {
		lp := Loop{Header: c.header, Chunked: chunked(c.header)}
		act, mag := classify(lp, c.sink, params)
		if act != c.act || mag != c.mag {
			t.Errorf("%q: got %s/%s, want %s/%s", c.header, act, mag, c.act, c.mag)
		}
	}
}

func TestNoFalsePositivesOutsideLoops(t *testing.T) {
	_, ops := writeTree(t, map[string]string{
		"b.go": "package p\n\nimport \"os\"\n\nfunc f(p string) { os.ReadFile(p); s := \"\"; s += p; _ = s }\n\nfunc g(xs []int) {\n\tfor range xs {\n\t\tfn := func() { os.ReadFile(\"x\") }\n\t\t_ = fn\n\t\ttotal := 0\n\t\ttotal += 1\n\t}\n}\n",
		"b.py": "import re\nPAT = re.compile('a')\n\ndef f(xs):\n    n = 0\n    for x in xs:\n        n += 1\n        PAT.match(x)\n",
	})
	a := New(ops, nil)
	for _, f := range []string{"b.go", "b.py"} {
		if got := a.File(f); len(got) != 0 {
			t.Errorf("%s: unexpected findings %v", f, summarize(got))
		}
	}
}

func TestDeterministic(t *testing.T) {
	root, ops := writeTree(t, directFixtures)
	testkit.WriteTree(t, root, map[string]string{"c.go": chainFixture})
	run := func() []byte {
		g, _ := codegraph.Build(ops, []string{root}, codegraph.Options{})
		a := New(ops, g)
		var files []string
		entries, _ := os.ReadDir(root)
		for _, e := range entries {
			files = append(files, filepath.Base(e.Name()))
		}
		sort.Strings(files)
		a.Prepare(files)
		var b strings.Builder
		for _, f := range files {
			for _, s := range summarize(a.File(f)) {
				b.WriteString(f + " " + s + "\n")
			}
		}
		return []byte(b.String())
	}
	testkit.AssertDeterministic(t, run)
}

// TestChainsCrossFileAndConfidenceFloor proves chains follow calls into other
// files and never through edges below the confidence floor: a helper name
// defined in two packages is ambiguous (0.30) and is not followed (REQ-106).
func TestChainsCrossFileAndConfidenceFloor(t *testing.T) {
	root, ops := writeTree(t, map[string]string{
		"app/loop.go": "package app\n\nfunc Run(ids []int) {\n\tfor range ids {\n\t\tload()\n\t\tpick()\n\t}\n}\n",
		"app/load.go": "package app\n\nfunc load() { db.Query(\"x\") }\n",
		"one/pick.go": "package one\n\nfunc pick() { db.Query(\"x\") }\n",
		"two/pick.go": "package two\n\nfunc pick() { db.Query(\"x\") }\n",
	})
	g, err := codegraph.Build(ops, []string{root}, codegraph.Options{})
	if err != nil {
		t.Fatal(err)
	}
	a := New(ops, g)
	a.Prepare([]string{"app/load.go", "app/loop.go", "one/pick.go", "two/pick.go"})
	got := strings.Join(summarize(a.File("app/loop.go")), "\n")
	if got != "query_in_loop@5 load actionable/grows_with_data via load" {
		t.Errorf("findings:\n%s", got)
	}
}

// TestChainLexicalTieBreak proves equal-length chains resolve to the
// lexically smallest path, whatever order edges were visited in.
func TestChainLexicalTieBreak(t *testing.T) {
	g := &codegraph.Graph{Symbols: map[string]*codegraph.SymbolNode{}}
	edge := func(from string, to ...string) {
		n := &codegraph.SymbolNode{ID: from}
		for _, t := range to {
			n.Out = append(n.Out, t)
			n.Edges = append(n.Edges, codegraph.Edge{To: t, Kind: codegraph.KindCalls, Confidence: 0.9})
		}
		g.Symbols[from] = n
	}
	edge("root", "z", "a") // z is visited first
	edge("z", "t")
	edge("a", "t")
	edge("t")
	got := Chain(g, "root", 3, 0.5, func(id string) bool { return id == "t" })
	if strings.Join(got, ">") != "root>a>t" {
		t.Errorf("chain = %v, want root>a>t", got)
	}
}
