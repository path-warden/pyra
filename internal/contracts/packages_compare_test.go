package contracts

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

func TestPackageManifests(t *testing.T) {
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{
		"go.mod":                  "module example.com/svc\n\ngo 1.22\n\nrequire (\n\texample.com/lib v1.0.0 // indirect\n)\nrequire example.com/other v0.1.0\n",
		"web/package.json":        `{"name": "@acme/web", "dependencies": {"@acme/ui": "1.0.0"}, "devDependencies": {"vitest": "1"}}`,
		"py/pyproject.toml":       "[project]\nname = \"Acme_Core\"\ndependencies = [\"acme-utils>=1.0\", \"requests\"]\n\n[tool.poetry.group.dev.dependencies]\npytest = \"*\"\n",
		"py/requirements-dev.txt": "# comment\n-r base.txt\nAcme.Tools==2\n",
		"rs/Cargo.toml":           "[package]\nname = \"acme-rs\"\n\n[dependencies]\nserde = \"1\"\nlib = { package = \"acme-lib\", path = \"../lib\" }\n",
		"jvm/pom.xml":             "<project><parent><groupId>com.acme</groupId><artifactId>parent</artifactId></parent><artifactId>svc</artifactId><dependencies><dependency><groupId>com.acme</groupId><artifactId>api</artifactId></dependency><dependency><groupId>${project.groupId}</groupId><artifactId>model</artifactId></dependency></dependencies></project>",
		"jvm/child/pom.xml":       "<project><parent><artifactId>svc</artifactId></parent><artifactId>child</artifactId></project>",
	})
	res, err := ExtractMember(context.Background(), "m", root)
	if err != nil {
		t.Fatal(err)
	}
	var pkgs, deps []string
	for _, p := range res.Packages {
		pkgs = append(pkgs, fmt.Sprintf("%s:%s %s:%d", p.Ecosystem, p.Name, p.File, p.Line))
	}
	for _, d := range res.Dependencies {
		deps = append(deps, fmt.Sprintf("%s:%s %s:%d", d.Ecosystem, d.Name, d.File, d.Line))
	}
	wantPkgs := []string{
		"cargo:acme-rs rs/Cargo.toml:2",
		"go:example.com/svc go.mod:1",
		"maven:com.acme:child jvm/child/pom.xml:1",
		"maven:com.acme:svc jvm/pom.xml:1",
		"npm:@acme/web web/package.json:1",
		"pypi:acme-core py/pyproject.toml:2",
	}
	if !reflect.DeepEqual(pkgs, wantPkgs) {
		t.Errorf("packages:\n got  %q\n want %q", pkgs, wantPkgs)
	}
	wantDeps := map[string]bool{
		"go:example.com/lib go.mod:6": true, "go:example.com/other go.mod:8": true,
		"npm:@acme/ui web/package.json:1": true, "npm:vitest web/package.json:1": true,
		"pypi:acme-utils py/pyproject.toml:3": true, "pypi:requests py/pyproject.toml:3": true,
		"pypi:pytest py/pyproject.toml:6": true, "pypi:acme-tools py/requirements-dev.txt:3": true,
		"cargo:serde rs/Cargo.toml:5": true, "cargo:acme-lib rs/Cargo.toml:6": true,
		"maven:com.acme:api jvm/pom.xml:1": true, "maven:com.acme:model jvm/pom.xml:1": true,
	}
	for _, d := range deps {
		delete(wantDeps, d)
	}
	if len(wantDeps) > 0 {
		t.Errorf("missing dependencies %v in %q", wantDeps, deps)
	}
}

const baseSpec = `openapi: 3.0.3
paths:
  /users/{id}:
    get:
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/User"
    patch:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [name]
              properties:
                name: {type: string}
                age: {type: integer}
      responses: {}
  /legacy:
    get:
      responses: {}
components:
  schemas:
    User:
      type: object
      properties:
        id: {type: string}
        email: {type: string}
        profile:
          type: object
          properties:
            bio: {type: string}
`

const headSpec = `openapi: 3.0.3
paths:
  /users/{userId}:
    get:
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: "#/components/schemas/User"
    patch:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [name, age, email]
              properties:
                name: {type: string}
                age: {type: string}
                email: {type: string}
      responses: {}
components:
  schemas:
    User:
      type: object
      properties:
        id: {type: integer}
        profile:
          type: object
          properties: {}
`

func TestCompareOpenAPI(t *testing.T) {
	cmp := CompareOpenAPI([]byte(baseSpec), []byte(headSpec))
	if cmp.Status != ComparisonCompared {
		t.Fatalf("status = %s (%s)", cmp.Status, cmp.Reason)
	}
	var got []string
	for _, f := range cmp.Findings {
		got = append(got, f.Kind+" "+f.Operation+" "+f.Property)
	}
	want := []string{
		"removed_operation http::GET::/legacy ",
		"property_type_changed http::GET::/users/{} id",
		"removed_response_property http::GET::/users/{} email",
		"removed_response_property http::GET::/users/{} profile.bio",
		"property_type_changed http::PATCH::/users/{} age",
		"request_property_now_required http::PATCH::/users/{} age",
		"request_property_now_required http::PATCH::/users/{} email",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings:\n got  %q\n want %q", got, want)
	}
	for _, c := range []struct{ base, head string }{{"", headSpec}, {baseSpec, ""}, {"not: [yaml", headSpec}, {"swagger: '2.0'", headSpec}} {
		if r := CompareOpenAPI([]byte(c.base), []byte(c.head)); r.Status != ComparisonUncertain || len(r.Findings) != 0 {
			t.Errorf("CompareOpenAPI(%.12q, …) = %+v, want uncertain with no findings", c.base, r)
		}
	}
}

// OKF-9S2QKMXCJ897 REQ-804, REQ-805: extraction is byte-identical across runs
// and performs no network access.
func TestExtractionDeterministicOffline(t *testing.T) {
	testkit.WithNoNetwork(t)
	root := t.TempDir()
	testkit.WriteTree(t, root, map[string]string{
		"openapi.yaml": baseSpec,
		"a.go":         "package a\n\nimport \"github.com/go-chi/chi/v5\"\n\nfunc R() { r := chi.NewRouter(); r.Get(\"/a\", h); r.Post(\"/b\", h) }\n",
		"c.ts":         "import axios from 'axios';\naxios.get('/a');\nfetch('/b', {method: 'POST'});\n",
	})
	testkit.AssertDeterministic(t, func() []byte {
		res, err := ExtractMember(context.Background(), "m", root)
		if err != nil {
			t.Fatal(err)
		}
		return []byte(fmt.Sprintf("%+v", res))
	})
}
