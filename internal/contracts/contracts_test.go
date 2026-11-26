package contracts

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/testkit"
)

func TestNormalize(t *testing.T) {
	cases := []struct{ method, path, want string }{
		{"get", "/Users/{id}", "GET /users/{}"},
		{"POST", "/users/:id/", "POST /users/{}"},
		{"", "users/<int:id>/posts", "ANY /users/{}/posts"},
		{"*", "//a///b//", "ANY /a/b"},
		{"delete", "/x/(?P<pk>[0-9]+)", "DELETE /x/{}"},
		{"get", "/search?q=1#frag", "GET /search"},
		{"get", "", "GET /"},
	}
	for _, c := range cases {
		if got := Normalize(c.method, c.path); got != c.want {
			t.Errorf("Normalize(%q, %q) = %q, want %q", c.method, c.path, got, c.want)
		}
	}
	if got := ID("get", "/Users/{id}"); got != "http::GET::/users/{}" {
		t.Errorf("ID = %q", got)
	}
}

// extract writes files to a member and returns "role method path [flags] file:line" lines.
func extract(t *testing.T, files map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	testkit.WriteTree(t, root, files)
	res, err := ExtractMember(context.Background(), "m", root)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range res.Contracts {
		s := fmt.Sprintf("%s %s %s %s", c.Role, c.Framework, c.Method, c.Path)
		if c.PrefixUnknown {
			s += " prefix_unknown"
		}
		if c.Unmatched != "" {
			s = fmt.Sprintf("%s %s %s unmatched:%s", c.Role, c.Framework, c.Method, c.Unmatched)
		}
		out = append(out, s+fmt.Sprintf(" %s:%d", c.File, c.Line))
	}
	sort.Strings(out)
	return out
}

func assertHas(t *testing.T, got []string, want ...string) {
	t.Helper()
	have := map[string]bool{}
	for _, g := range got {
		have[g] = true
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("missing %q\n got:\n  %s", w, strings.Join(got, "\n  "))
		}
	}
}

func assertNone(t *testing.T, got []string, substr string) {
	t.Helper()
	for _, g := range got {
		if strings.Contains(g, substr) {
			t.Errorf("unexpected %q", g)
		}
	}
}

func TestProviders_OpenAPI(t *testing.T) {
	got := extract(t, map[string]string{
		"api/openapi.yaml": "openapi: 3.0.3\nservers:\n  - url: https://api.example.com/v1\npaths:\n  /users/{id}:\n    get:\n      responses: {}\n    delete:\n      responses: {}\n  /users:\n    post:\n      responses: {}\n",
		"spec.json":        `{"openapi": "3.1.0", "paths": {"/health": {"get": {}}}}`,
		"swagger.yaml":     "swagger: '2.0'\npaths:\n  /old:\n    get: {}\n",
		"config.yaml":      "paths:\n  /nope:\n    get: {}\n",
	})
	assertHas(t, got,
		"provider openapi GET /v1/users/{} api/openapi.yaml:6",
		"provider openapi DELETE /v1/users/{} api/openapi.yaml:8",
		"provider openapi POST /v1/users api/openapi.yaml:11",
		"provider openapi GET /health spec.json:1")
	assertNone(t, got, "/old")
	assertNone(t, got, "/nope")
}

func TestProviders_Go(t *testing.T) {
	got := extract(t, map[string]string{
		"chi.go": `package main

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func main() {
	r := chi.NewRouter()
	r.Get("/users/{id}", h)
	r.Route("/admin", func(r chi.Router) {
		r.Post("/jobs", h)
	})
	r.Mount("/api", apiRouter())
	http.ListenAndServe(":8080", r)
}

func apiRouter() http.Handler {
	r := chi.NewRouter()
	r.Delete("/orders/{id}", h)
	return r
}

func register(r chi.Router) {
	r.Put("/settings", h)
}
`,
		"gin.go": `package web

import "github.com/gin-gonic/gin"

func Routes() {
	r := gin.Default()
	v1 := r.Group("/v1")
	v1.GET("/items/:id", h)
	r.Any("/ping", h)
}
`,
		"mux.go": `package mux

import "net/http"

func Serve() {
	http.HandleFunc("GET /health", h)
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", h)
	http.Get("/not-a-route")
}
`,
	})
	assertHas(t, got,
		"provider chi GET /users/{} chi.go:11",
		"provider chi POST /admin/jobs chi.go:13",
		"provider chi DELETE /api/orders/{} chi.go:21",
		"provider chi PUT /settings prefix_unknown chi.go:26",
		"provider gin GET /v1/items/{} gin.go:8",
		"provider gin ANY /ping gin.go:9",
		"provider net/http GET /health mux.go:6",
		"provider net/http ANY /metrics mux.go:8")
	assertNone(t, got, "provider net/http GET /not-a-route")
}

func TestProviders_Python(t *testing.T) {
	got := extract(t, map[string]string{
		"main.py": `from fastapi import FastAPI, APIRouter

app = FastAPI()
items = APIRouter(prefix="/items")
loose = APIRouter(prefix="/loose")

@app.get("/health")
def health():
    return 1

@items.get("/{item_id}")
def read(item_id: int):
    return item_id

@loose.post("/x")
def x():
    return 1

app.include_router(items, prefix="/api")
`,
		"flask_app.py": `from flask import Flask, Blueprint

app = Flask(__name__)
bp = Blueprint("b", __name__, url_prefix="/bp")

@app.route("/legacy", methods=["GET", "POST"])
def legacy():
    return ""

@bp.get("/thing")
def thing():
    return ""

app.register_blueprint(bp)
`,
		"proj/urls.py": "from django.urls import path, include, re_path\n\nurlpatterns = [\n    path(\"api/\", include(\"shop.urls\")),\n    path(\"about/\", views.about),\n]\n",
		"shop/urls.py": "from django.urls import path, re_path\n\nurlpatterns = [\n    path(\"orders/<int:pk>/\", views.order),\n    re_path(r\"^carts/(?P<id>[0-9]+)/$\", views.cart),\n]\n",
	})
	assertHas(t, got,
		"provider fastapi GET /health main.py:7",
		"provider fastapi GET /api/items/{} main.py:11",
		"provider fastapi POST /loose/x prefix_unknown main.py:15",
		"provider flask GET /legacy flask_app.py:6",
		"provider flask POST /legacy flask_app.py:6",
		"provider flask GET /bp/thing flask_app.py:10",
		"provider django ANY /about proj/urls.py:5",
		"provider django ANY /api/orders/{} shop/urls.py:4",
		"provider django ANY /api/carts/{} shop/urls.py:5")
}

func TestProviders_JS(t *testing.T) {
	got := extract(t, map[string]string{
		"server.js": `const express = require('express');
const app = express();
const users = express.Router();
users.get('/:id', h);
app.use('/users', users);
app.post('/login', h);
app.route('/book').get(h).put(h);
const cache = new Map();
cache.get('/not-a-route');
`,
		"routes/orders.ts": `import { Router } from 'express';
const router = Router();
router.delete('/orders/:id', h);
export default router;
`,
		"users.controller.ts": `import { Controller, Get, Post } from '@nestjs/common';

@Controller('accounts')
export class AccountsController {
  @Get(':id')
  find() {}

  @Post()
  create() {}
}
`,
	})
	assertHas(t, got,
		"provider express GET /users/{} server.js:4",
		"provider express POST /login server.js:6",
		"provider express GET /book server.js:7",
		"provider express PUT /book server.js:7",
		"provider express DELETE /orders/{} prefix_unknown routes/orders.ts:3",
		"provider nestjs GET /accounts/{} users.controller.ts:5",
		"provider nestjs POST /accounts users.controller.ts:8")
	assertNone(t, got, "not-a-route")
}

func TestProviders_Spring(t *testing.T) {
	got := extract(t, map[string]string{
		"src/UserController.java": `package demo;

import org.springframework.web.bind.annotation.*;

@RestController
@RequestMapping("/api/users")
public class UserController {
    @GetMapping("/{id}")
    public User get(@PathVariable String id) { return null; }

    @PostMapping
    public User create() { return null; }

    @RequestMapping(value = "/search", method = RequestMethod.GET)
    public List<User> search() { return null; }
}
`,
		"src/ItemController.kt": `package demo

import org.springframework.web.bind.annotation.*

@RestController
@RequestMapping("/api/items")
class ItemController {
    @GetMapping("/{id}")
    fun get(@PathVariable id: String): Item = TODO()

    @DeleteMapping(path = "/{id}")
    fun delete(@PathVariable id: String) {}
}
`,
	})
	assertHas(t, got,
		"provider spring GET /api/users/{} src/UserController.java:8",
		"provider spring POST /api/users src/UserController.java:11",
		"provider spring GET /api/users/search src/UserController.java:14",
		"provider spring GET /api/items/{} src/ItemController.kt:8",
		"provider spring DELETE /api/items/{} src/ItemController.kt:11")
}

func TestConsumers(t *testing.T) {
	got := extract(t, map[string]string{
		"client.ts": `import axios from 'axios';
import shared from './http';

const API = '/api';
const api = axios.create({ baseURL: '/v1' });
const remote = axios.create({ baseURL: process.env.URL });

export async function load(id: string, m: string, url: string) {
  await fetch(` + "`${API}/users/${id}`" + `, { method: 'POST' });
  await fetch('/health');
  await axios.get(API + '/items');
  await api.delete('/orders/' + id);
  await axios({ url: '/reports', method: 'PUT' });
  await axios({ url: '/reports', method: m });
  await fetch(url);
  await fetch(` + "`/files/prefix-${id}`" + `);
  await remote.get('/x');
  await shared.get('/shared');
}
`,
		"http.ts": "import axios from 'axios';\nexport default axios.create({ baseURL: '/s' });\n",
		"client.py": `import requests
import httpx

BASE = "http://users-svc/api"

def run(uid, method, host):
    requests.get(f"{BASE}/users/{uid}")
    requests.post(BASE + "/users", json={})
    requests.request(method, BASE + "/x")
    requests.get(f"http://{host}/users")
    with httpx.Client(base_url="http://svc/v2") as client:
        client.get("/health")
`,
		"client.go": `package client

import (
	"fmt"
	"net/http"
)

const base = "http://svc/api"

func Call(id int, m string) {
	http.Get(base + "/users/" + fmt.Sprint(id))
	http.NewRequest(http.MethodPost, fmt.Sprintf("%s/orders/%d", base, id), nil)
	http.NewRequest(m, base+"/x", nil)
}
`,
		"Client.java": `package demo;

import org.springframework.web.client.RestTemplate;
import org.springframework.web.reactive.function.client.WebClient;

public class Client {
    static final String BASE = "http://svc/api";
    private final WebClient web = WebClient.create("http://svc/wc");

    void call(String id) {
        restTemplate.getForObject(BASE + "/users/" + id, User.class);
        restTemplate.exchange(BASE + "/orders", HttpMethod.POST, e, T.class);
        web.get().uri("/items/{id}", id).retrieve();
        injected.post().uri("/items").retrieve();
    }
}
`,
	})
	assertHas(t, got,
		"consumer fetch POST /api/users/{} client.ts:9",
		"consumer fetch GET /health client.ts:10",
		"consumer axios GET /api/items client.ts:11",
		"consumer axios DELETE /v1/orders/{} client.ts:12",
		"consumer axios PUT /reports client.ts:13",
		"consumer axios ANY unmatched:computed_method client.ts:14",
		"consumer fetch GET unmatched:unknown_base client.ts:15",
		"consumer fetch GET unmatched:dynamic_url client.ts:16",
		"consumer axios GET unmatched:unknown_base client.ts:17",
		"consumer axios GET unmatched:unknown_base client.ts:18",
		"consumer requests GET /api/users/{} client.py:7",
		"consumer requests POST /api/users client.py:8",
		"consumer requests ANY unmatched:computed_method client.py:9",
		"consumer requests GET unmatched:unknown_base client.py:10",
		"consumer httpx GET /v2/health client.py:12",
		"consumer net/http GET /api/users/{} client.go:11",
		"consumer net/http POST /api/orders/{} client.go:12",
		"consumer net/http ANY unmatched:computed_method client.go:13",
		"consumer resttemplate GET /api/users/{} Client.java:11",
		"consumer resttemplate POST /api/orders Client.java:12",
		"consumer webclient GET /wc/items/{} Client.java:13",
		"consumer webclient POST unmatched:unknown_base Client.java:14")
}

func TestLinkAll(t *testing.T) {
	p := func(repo, method, path string, unknown bool) Contract {
		c := newContract(RoleProvider, repo, "p.go", 1, "chi", method, path)
		c.PrefixUnknown = unknown
		return c
	}
	c := func(method, path string) Contract {
		return newContract(RoleConsumer, "web", "c.ts", 2, "axios", method, path)
	}
	providers := []Contract{
		p("api", "GET", "/users/{}", false),
		p("api", "POST", "/orders", true),
		p("api", "ANY", "/health", false),
		p("gw", "GET", "/reports", false),
	}
	consumers := []Contract{
		c("GET", "/users/{}"),
		c("POST", "/svc/orders"),
		c("GET", "/health"),
		c("GET", "/gateway/reports"),
		c("GET", "/nothing"),
		{Role: RoleConsumer, Repo: "web", File: "c.ts", Line: 9, Unmatched: UnmatchedDynamicURL},
	}
	links := LinkAll(providers, consumers, map[string][]string{"gw": {"/gateway"}})
	var got []string
	for _, l := range links {
		got = append(got, l.Match+" "+l.Provider.Repo+" "+l.Provider.ID+" <- "+l.Consumer.ID)
	}
	want := []string{
		"exact api http::ANY::/health <- http::GET::/health",
		"candidate gw http::GET::/reports <- http::GET::/gateway/reports",
		"exact api http::GET::/users/{} <- http::GET::/users/{}",
		"candidate api http::POST::/orders <- http::POST::/svc/orders",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links:\n got  %q\n want %q", got, want)
	}
}
