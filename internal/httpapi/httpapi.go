// Package httpapi exposes the repository seam through authenticated HTTP APIs.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/chasedputnam/pyra/internal/coverage"
	"github.com/chasedputnam/pyra/internal/dashboard"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/knowledge"
	"github.com/chasedputnam/pyra/internal/security"
	"github.com/chasedputnam/pyra/internal/statepath"
	"github.com/chasedputnam/pyra/internal/workspace"
)

type Config struct {
	Repository              intelligence.Repository
	Root                    string
	Addr                    string
	AuthToken               string
	TLSCertFile, TLSKeyFile string
	AllowedOrigins          []string
	MaxBodyBytes            int64
	Timeout                 time.Duration
	Logger                  *log.Logger
	AllowNonLoopback        bool
	// OpenRepository opens a workspace member's intelligence backend for
	// tools called with `repo` (nil: intelligence.NewRepository).
	OpenRepository workspace.Opener
	// ContextManifest makes each tool result list its sources in
	// _meta.sources (`pyra serve --context-manifest`, OKF-GRGF6NN9NVWE
	// REQ-1101).
	ContextManifest bool
	// MaxIndexAge, when positive, refuses each tool call with an
	// index_too_old error result unless the index matches the working tree
	// and is at most this many seconds old (`pyra serve --max-index-age`,
	// REQ-1102).
	MaxIndexAge int64
}

type Server struct {
	cfg  Config
	http *http.Server
}

// HTTPConfig is retained as a descriptive alias for callers configuring the adapter.
type HTTPConfig = Config

func NewHTTPHandler(cfg Config) (http.Handler, error) { return NewHandler(cfg) }
func NewHTTPServer(cfg Config) (*Server, error)       { return NewServer(cfg) }

func NewHandler(cfg Config) (http.Handler, error) {
	if cfg.Repository == nil {
		return nil, errors.New("httpapi: repository is required")
	}
	if cfg.AuthToken == "" {
		return nil, errors.New("httpapi: authentication is required")
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 1 << 20
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	mux := http.NewServeMux()
	api := &api{cfg: cfg}
	mux.HandleFunc("/healthz", api.health)
	mux.HandleFunc("/v1/status", api.status)
	mux.HandleFunc("/v1/repository/status", api.status)
	mux.HandleFunc("/v1/refresh", api.refresh)
	mux.HandleFunc("/v1/query", api.query)
	for _, name := range []string{"knowledge", "analysis", "coverage", "security", "workspace"} {
		mux.HandleFunc("/v1/"+name, api.generic)
	}
	mux.HandleFunc("/mcp", api.mcp)
	mux.HandleFunc("/mcp/stream", api.mcp)
	mux.HandleFunc("/sse", api.sse)
	mux.HandleFunc("/mcp/sse", api.sse)
	mux.HandleFunc("/dashboard", api.dashboard)
	mux.HandleFunc("/dashboard/", api.dashboard)
	return api.middleware(mux), nil
}

func NewServer(cfg Config) (*Server, error) {
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:0"
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 1 << 20
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.AuthToken == "" {
		return nil, errors.New("httpapi: authentication is required")
	}
	if !cfg.AllowNonLoopback && !isLoopback(cfg.Addr) && (cfg.AuthToken == "" || cfg.TLSCertFile == "" || cfg.TLSKeyFile == "") {
		return nil, errors.New("httpapi: non-loopback serving requires authentication and TLS")
	}
	h, err := NewHandler(cfg)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, http: &http.Server{
		Addr:              cfg.Addr,
		Handler:           h,
		ReadHeaderTimeout: cfg.Timeout,
		ReadTimeout:       cfg.Timeout,
		WriteTimeout:      cfg.Timeout,
		IdleTimeout:       cfg.Timeout,
	}}
	return s, nil
}
func (s *Server) Handler() http.Handler { return s.http.Handler }
func (s *Server) Serve() error {
	if s.cfg.TLSCertFile != "" && s.cfg.TLSKeyFile != "" {
		return s.http.ListenAndServeTLS(s.cfg.TLSCertFile, s.cfg.TLSKeyFile)
	}
	return s.http.ListenAndServe()
}
func (s *Server) Close() error { return s.http.Close() }
func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "localhost" || host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type api struct{ cfg Config }

// mcpToolNames is the HTTP transport's stable Annex B inventory. The stdio
// server registers these alongside its historical bundle tools.
var mcpToolNames = []string{
	"get_answer", "get_context", "get_symbol", "search_codebase",
	"get_risk", "get_change_risk", "get_why", "get_overview",
	"get_dead_code", "get_health", "list_repos", "get_architecture",
	"get_blast_radius", "get_dependency_path", "get_execution_flows",
	"generate_refactoring_code", "get_conformance",
}

func (a *api) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			if !a.originAllowed(origin, r.Host) {
				http.Error(w, "origin forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization,Content-Type")
			w.Header().Set("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		public := r.URL.Path == "/healthz" || r.URL.Path == "/dashboard" || strings.HasPrefix(r.URL.Path, "/dashboard/")
		if !public {
			const prefix = "Bearer "
			got := r.Header.Get("Authorization")
			if !strings.HasPrefix(got, prefix) || !secureEqual(strings.TrimPrefix(got, prefix), a.cfg.AuthToken) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), a.cfg.Timeout)
		defer cancel()
		r = r.WithContext(ctx)
		a.cfg.Logger.Printf("http %s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}
func secureEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}
func (a *api) originAllowed(origin, requestHost string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	if strings.EqualFold(parsed.Host, requestHost) && loopbackRequestHost(requestHost) {
		return true
	}
	for _, v := range a.cfg.AllowedOrigins {
		if v == "*" || v == origin {
			return true
		}
	}
	return false
}
func loopbackRequestHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
func (a *api) decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, a.cfg.MaxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid request", http.StatusBadRequest)
		}
		return false
	}
	return true
}
func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	writeJSON(w, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}

// writeIndexTooOld answers a tools/call that --max-index-age refused with a
// tool error result whose text is the refusal's JSON body, as the stdio face
// does (OKF-GRGF6NN9NVWE REQ-1102). It reports whether err was such a refusal.
func writeIndexTooOld(w http.ResponseWriter, id json.RawMessage, err error) bool {
	var e *intelligence.IndexTooOldError
	if !errors.As(err, &e) {
		return false
	}
	body, merr := json.MarshalIndent(e.Body(), "", "  ")
	if merr != nil {
		return false
	}
	writeRPCResult(w, id, map[string]any{"content": []any{map[string]any{"type": "text", "text": string(body)}}, "isError": true})
	return true
}

func (a *api) mcp(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string                     `json:"name"`
			Arguments map[string]json.RawMessage `json:"arguments"`
		} `json:"params"`
	}
	if !a.decode(w, r, &req) {
		return
	}
	switch req.Method {
	case "initialize":
		writeRPCResult(w, req.ID, map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "pyra", "version": "0.1.0"},
		})
		return
	case "tools/list":
		tools := make([]map[string]any, 0, len(mcpToolNames))
		for _, name := range mcpToolNames {
			tools = append(tools, httpToolSchema(name))
		}
		writeRPCResult(w, req.ID, map[string]any{"tools": tools})
	case "resources/list":
		writeRPCResult(w, req.ID, map[string]any{"resources": []any{}})
	case "tools/call":
		name := req.Params.Name
		if !containsMCPTool(name) {
			writeRPCError(w, req.ID, -32602, "tool not found")
			return
		}
		args := make(map[string]any, len(req.Params.Arguments))
		for k, raw := range req.Params.Arguments {
			var v any
			if json.Unmarshal(raw, &v) == nil {
				args[k] = v
			}
		}
		var out any
		if spec, ok := intelligence.ToolSpecByName(name); ok {
			// Plan patches need the code-health session the stdio server
			// holds; say so rather than silently returning the listing.
			if id, _ := args["plan_id"].(string); name == "generate_refactoring_code" && strings.TrimSpace(id) != "" {
				writeRPCError(w, req.ID, -32602, "plan_id is served by the stdio MCP server (pyra serve --mcp); the HTTP face lists deletion proposals only")
				return
			}
			opts := intelligence.CallOptions{Sources: a.cfg.ContextManifest, MaxIndexAge: a.cfg.MaxIndexAge}
			env, handled, err := workspace.CallToolWith(r.Context(), a.cfg.Root, spec, args, a.opener(), opts)
			if !handled {
				env, err = intelligence.CallToolWith(r.Context(), a.cfg.Repository, a.cfg.Root, spec, args, opts)
			}
			if writeIndexTooOld(w, req.ID, err) {
				return
			}
			if err != nil {
				writeRPCError(w, req.ID, -32603, err.Error())
				return
			}
			out = env
		} else {
			if writeIndexTooOld(w, req.ID, intelligence.CheckIndexAge(r.Context(), a.cfg.Repository, a.cfg.Root, a.cfg.MaxIndexAge)) {
				return
			}
			text, _ := args["text"].(string)
			if text == "" {
				text, _ = args["query"].(string)
			}
			res, err := a.cfg.Repository.Query(r.Context(), intelligence.QueryRequest{
				Operation: intelligence.OperationQuery,
				Mode:      name,
				Text:      text,
				Limits:    intelligence.Limits{MaxResults: 20},
			})
			if err != nil {
				writeRPCError(w, req.ID, -32603, err.Error())
				return
			}
			out = res
			if a.cfg.ContextManifest {
				src, err := intelligence.ResultSources(r.Context(), a.cfg.Root, res)
				if err != nil {
					writeRPCError(w, req.ID, -32603, err.Error())
					return
				}
				out = intelligence.SourcedResult{QueryResult: res, Sources: src}
			}
		}
		data, err := json.Marshal(out)
		if err != nil {
			writeRPCError(w, req.ID, -32603, "failed to encode tool result")
			return
		}
		writeRPCResult(w, req.ID, map[string]any{"content": []any{map[string]any{"type": "text", "text": string(data)}}})
	default:
		writeRPCError(w, req.ID, -32601, "method not found")
	}
}

func containsMCPTool(name string) bool {
	for _, candidate := range mcpToolNames {
		if candidate == name {
			return true
		}
	}
	return false
}

// httpToolSchema lists a tool with its typed intelligence spec when one exists,
// so the HTTP and stdio MCP transports declare identical parameters. Tools the
// stdio server serves from legacy handlers keep the text/query schema here.
func httpToolSchema(name string) map[string]any {
	spec, ok := intelligence.ToolSpecByName(name)
	if !ok {
		return map[string]any{
			"name":        name,
			"description": "Query repository intelligence: " + name,
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"text": map[string]string{"type": "string"}, "query": map[string]string{"type": "string"}},
			},
		}
	}
	props := make(map[string]any, len(spec.Params))
	for _, p := range spec.Params {
		prop := map[string]any{"type": p.Type, "description": p.Description}
		if p.Type == intelligence.ParamArray {
			prop["items"] = map[string]string{"type": "string"}
		}
		props[p.Name] = prop
	}
	return map[string]any{
		"name":        name,
		"description": spec.Description,
		"inputSchema": map[string]any{"type": "object", "properties": props},
		"annotations": map[string]bool{"readOnlyHint": true, "destructiveHint": false},
	}
}
func (a *api) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "service": "pyra"})
}
func (a *api) status(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	v, err := a.cfg.Repository.Status(r.Context(), intelligence.StatusRequest{Operation: intelligence.OperationStatus, Detail: true})
	a.respond(w, v, err)
}
func (a *api) refresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var q intelligence.RefreshRequest
	if !a.decode(w, r, &q) {
		return
	}
	q.Operation = intelligence.OperationRefresh
	v, err := a.cfg.Repository.Refresh(r.Context(), q)
	a.respond(w, v, err)
}
func (a *api) query(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var q intelligence.QueryRequest
	if !a.decode(w, r, &q) {
		return
	}
	q.Operation = intelligence.OperationQuery
	v, err := a.cfg.Repository.Query(r.Context(), q)
	a.respond(w, v, err)
}
func (a *api) generic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var q intelligence.QueryRequest
	if !a.decode(w, r, &q) {
		return
	}
	q.Operation = intelligence.OperationQuery
	domain := strings.TrimPrefix(r.URL.Path, "/v1/")
	q.Targets = []string{domain}
	if a.cfg.Root == "" {
		v, err := a.cfg.Repository.Query(r.Context(), q)
		a.respond(w, v, err)
		return
	}
	switch domain {
	case "analysis":
		v, err := a.cfg.Repository.Query(r.Context(), q)
		a.respond(w, v, err)
	case "knowledge":
		a.knowledge(w, r, q)
	case "coverage":
		store, err := coverage.NewStore(a.cfg.Root)
		if err != nil {
			a.respond(w, nil, err)
			return
		}
		snapshot, err := store.Load(r.Context())
		if os.IsNotExist(err) {
			a.respond(w, map[string]any{"available": false, "runs": []any{}}, nil)
			return
		}
		a.respond(w, snapshot, err)
	case "security":
		scanner := security.NewScanner(security.Config{Root: a.cfg.Root})
		var v security.Result
		var err error
		if strings.ReplaceAll(q.Mode, "-", "_") == "history" {
			v, err = scanner.ScanHistory(r.Context())
		} else {
			v, err = scanner.Scan(r.Context())
		}
		a.respond(w, v, err)
	case "workspace":
		path := statepath.Intelligence(a.cfg.Root, "workspace.json")
		v, err := workspace.Load(path)
		if os.IsNotExist(err) {
			v, err = workspace.NewManifest(a.cfg.Root)
		}
		a.respond(w, v, err)
	default:
		http.Error(w, "domain not found", http.StatusNotFound)
	}
}

func (a *api) knowledge(w http.ResponseWriter, r *http.Request, q intelligence.QueryRequest) {
	store := knowledge.NewStore(a.cfg.Root)
	mode := strings.ReplaceAll(strings.ToLower(q.Mode), "-", "_")
	if mode == "generate" {
		model, err := knowledge.GenerateFromRepository(r.Context(), a.cfg.Root, a.cfg.Repository)
		if err == nil {
			err = store.Save(model)
		}
		a.respond(w, model, err)
		return
	}
	model, err := store.Load()
	if os.IsNotExist(err) {
		a.respond(w, knowledge.Model{}, nil)
		return
	}
	if err != nil {
		a.respond(w, nil, err)
		return
	}
	if mode == "page" || mode == "expand" || mode == "export" || mode == "style" {
		for _, page := range model.Pages {
			if page.ID == q.Text || string(page.Kind) == q.Text {
				a.respond(w, page, nil)
				return
			}
		}
		a.respond(w, nil, fmt.Errorf("knowledge page %q not found", q.Text))
		return
	}
	if mode == "corrections" || mode == "correction_history" {
		a.respond(w, model.Corrections, nil)
		return
	}
	a.respond(w, model, nil)
}
func (a *api) respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		code := http.StatusInternalServerError
		var e *intelligence.Error
		if errors.As(err, &e) && e.Code == "invalid_request" {
			code = http.StatusBadRequest
		}
		http.Error(w, fmt.Sprintf("%v", err), code)
		return
	}
	writeJSON(w, v)
}
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// mcp and sse are intentionally small transport adapters. They expose the same
// repository registry as REST and never expose Repository.Mutate.
func (a *api) sse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = fmt.Fprint(w, "event: endpoint\ndata: /mcp\n\n")
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}
func (a *api) dashboard(w http.ResponseWriter, r *http.Request) { dashboard.Handler().ServeHTTP(w, r) }

// opener returns the configured member opener.
func (a *api) opener() workspace.Opener {
	if a.cfg.OpenRepository != nil {
		return a.cfg.OpenRepository
	}
	return func(root string) (intelligence.Repository, error) { return intelligence.NewRepository(root) }
}
