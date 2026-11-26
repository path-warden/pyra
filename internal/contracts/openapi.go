package contracts

import (
	"net/url"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chasedputnam/pyra/internal/codeintel"
)

// openAPIMethods are the operation keys of an OpenAPI path item.
var openAPIMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// openAPIExtractor extracts one provider per OpenAPI 3.x operation (REQ-101).
type openAPIExtractor struct{}

func (openAPIExtractor) Name() string { return "openapi" }

// isOpenAPICandidate reports files that may hold an OpenAPI document.
func isOpenAPICandidate(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	return ext == ".json" || ext == ".yaml" || ext == ".yml"
}

func (openAPIExtractor) Extract(repo string, ops *codeintel.Ops, files []string) ([]Contract, error) {
	var out []Contract
	for _, rel := range files {
		if !isOpenAPICandidate(rel) {
			continue
		}
		base := strings.ToLower(path.Base(rel))
		named := strings.HasPrefix(base, "openapi") || strings.HasPrefix(base, "swagger")
		b, err := readMemberFile(ops, rel)
		if err != nil || len(b) > 8<<20 {
			continue
		}
		if !named && !strings.Contains(string(b), "openapi") {
			continue
		}
		doc, ok := parseOpenAPI(b)
		if !ok {
			continue
		}
		for _, op := range doc.operations() {
			out = append(out, newContract(RoleProvider, repo, rel, op.line, "openapi", op.method, op.path))
		}
	}
	return out, nil
}

// openAPIDoc is a parsed OpenAPI 3.x document.
type openAPIDoc struct {
	root   *yaml.Node // the mapping node
	prefix string     // servers[0].url path
}

type openAPIOp struct {
	method string
	path   string // with the server prefix, as written
	line   int
	node   *yaml.Node // the operation mapping
}

// parseOpenAPI decodes JSON or YAML and accepts only `openapi: 3.*`.
func parseOpenAPI(b []byte) (*openAPIDoc, bool) {
	var root yaml.Node
	if err := yaml.Unmarshal(b, &root); err != nil || len(root.Content) == 0 {
		return nil, false
	}
	m := root.Content[0]
	if m.Kind != yaml.MappingNode {
		return nil, false
	}
	v := mapGet(m, "openapi")
	if v == nil || !strings.HasPrefix(strings.TrimSpace(v.Value), "3") {
		return nil, false
	}
	doc := &openAPIDoc{root: m}
	if servers := mapGet(m, "servers"); servers != nil && servers.Kind == yaml.SequenceNode && len(servers.Content) > 0 {
		if u := mapGet(servers.Content[0], "url"); u != nil {
			doc.prefix = serverPath(u.Value)
		}
	}
	return doc, true
}

// serverPath is the path component of a server URL ("" when none).
func serverPath(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "/") {
		return strings.TrimSuffix(s, "/")
	}
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		return strings.TrimSuffix(u.Path, "/")
	}
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			return strings.TrimSuffix(rest[j:], "/")
		}
	}
	return ""
}

// operations lists the document's operations in sorted (path, method) order.
func (d *openAPIDoc) operations() []openAPIOp {
	paths := mapGet(d.root, "paths")
	if paths == nil || paths.Kind != yaml.MappingNode {
		return nil
	}
	var out []openAPIOp
	for i := 0; i+1 < len(paths.Content); i += 2 {
		p, item := paths.Content[i], paths.Content[i+1]
		if item.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(item.Content); j += 2 {
			k := strings.ToLower(item.Content[j].Value)
			for _, m := range openAPIMethods {
				if k == m {
					out = append(out, openAPIOp{method: strings.ToUpper(m), path: joinPath(d.prefix, p.Value), line: item.Content[j].Line, node: item.Content[j+1]})
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].path != out[j].path {
			return out[i].path < out[j].path
		}
		return out[i].method < out[j].method
	})
	return out
}

// mapGet returns the value of key in a YAML mapping node.
func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
