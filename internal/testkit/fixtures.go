package testkit

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// WriteTree writes files (repository-relative slash path → content) under root.
func WriteTree(t testing.TB, root string, files map[string]string) {
	t.Helper()
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(files[rel]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// PolyglotGraphFixture is the code-graph compatibility fixture: a small
// repository in every language parsed before graph edge resolution
// (OKF-N3GWW3KZRC56), with name collisions, imports, method receivers, and
// re-exports. Its `Out` adjacency, `pyra graph` text, and `pyra dead-code`
// output are pinned by goldens captured before that slice, so it must not
// change and must not gain files in languages parsed only after it.
func PolyglotGraphFixture() map[string]string {
	return map[string]string{
		// Go: module-path imports, method receivers, and a Get collision.
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"store/store.go": `package store

type Store struct{}

func New() *Store { return &Store{} }

func (s *Store) Get() string { return "" }

func (s *Store) Put() { s.Get() }
`,
		"cache/cache.go": `package cache

type Cache struct{}

func (c *Cache) Get() string { return "" }

func Helper() {}
`,
		"app/app.go": `package app

import (
	"example.com/app/cache"
	"example.com/app/store"
)

func Run() {
	s := store.New()
	s.Get()
	var c cache.Cache
	c.Get()
	cache.Helper()
	local()
}

func local() {}
`,
		"app/other.go": `package app

func unusedHelper() { local() }
`,

		// Python: package re-export, self calls, and a validate collision.
		"pkg/__init__.py": "from .models import User\n",
		"pkg/models.py": `class User:
    def save(self):
        self.validate()

    def validate(self):
        return True
`,
		"pkg/admin.py": `class Admin:
    def save(self):
        return None

    def validate(self):
        return False
`,
		"main.py": `from pkg import User


def run():
    u = User()
    u.save()


def _orphan():
    return 1
`,

		// TypeScript: path aliases, a barrel, a class method, and an add collision.
		"tsconfig.json": `{
  // path aliases
  "compilerOptions": {
    "baseUrl": ".",
    "paths": { "@lib/*": ["lib/*"] },
  },
}
`,
		"lib/math.ts": `export function add(a: number, b: number): number {
  return a + b;
}

export class Calc {
  sum(): number {
    return add(1, 2);
  }
}
`,
		"lib/index.ts": "export { add, Calc } from './math';\n",
		"other/math2.ts": `export function add(): number {
  return 0;
}
`,
		"src/main.ts": `import { add } from '@lib/math';
import { Calc } from '../lib';

export function main(): number {
  const c: Calc = new Calc();
  return add(1, 2) + c.sum();
}
`,
		"src/view.tsx": `import { add } from '../lib/math';

export function View() {
  return <div>{add(1, 2)}</div>;
}
`,

		// JavaScript: package.json workspaces, an external package, a fmt collision.
		"package.json": `{"name": "root", "private": true, "workspaces": ["packages/*"]}
`,
		"packages/util/package.json": `{"name": "@acme/util", "main": "src/index.js"}
`,
		"packages/util/src/index.js": `export function fmt(v) {
  return String(v);
}
`,
		"web/app.js": `import { fmt } from '@acme/util';
import React from 'react';

export function render() {
  return fmt(React.version);
}

function fmt2() {
  return fmt(2);
}
`,
		"web/legacy.js": `export function fmt(v) {
  return v;
}
`,

		// Java: package imports, typed locals, and a save collision.
		"src/main/java/com/acme/core/Repo.java": `package com.acme.core;

public class Repo {
    public void save() {}
}
`,
		"src/main/java/com/acme/other/Cache.java": `package com.acme.other;

public class Cache {
    public void save() {}
}
`,
		"src/main/java/com/acme/app/App.java": `package com.acme.app;

import com.acme.core.Repo;

public class App {
    public static void main(String[] args) {
        Repo r = new Repo();
        r.save();
    }
}
`,

		// Rust: module paths, impl methods, and a helper collision.
		"src/lib.rs": `mod util;

pub fn start() {
    util::helper();
    let s = Server::new();
    s.handle();
}
`,
		"src/util.rs": `pub fn helper() {}

pub struct Server;

impl Server {
    pub fn new() -> Server {
        Server
    }

    pub fn handle(&self) {}
}
`,
		"src/other.rs": "pub fn helper() {}\n",
	}
}
