package testkit

import (
	"strconv"
	"testing"
)

// The compatibility fixtures pin the output of existing commands before the
// Sidekick integration work changes the code beneath them (OKF-GRGF6NN9NVWE
// REQ-1601). Each one is a repository with full history: 23 commits, so the
// change-risk baseline reaches its 20-commit minimum and a ranking is produced,
// a file pair that always changes together, an Accepted decision that governs
// one file, and a staged change to that governed, depended-on file that does not
// include its test or its co-change partner.
//
// Do not change a fixture to fit new behavior. A task that changes output on
// purpose regenerates the goldens and says why in its commit.

// compatHistory is the number of commits after the seed commit.
const compatHistory = 22

// CompatGoRepo builds the Go compatibility fixture and returns its root.
func CompatGoRepo(t testing.TB) string {
	t.Helper()
	r := NewGitRepo(t)
	r.Commit("seed the store module", map[string]string{
		".gitignore":          ".pyra/\n",
		"go.mod":              "module example.com/app\n\ngo 1.22\n",
		"store/store.go":      goStore(0),
		"store/config.go":     goConfig(0),
		"store/store_test.go": "package store\n\nimport \"testing\"\n\nfunc TestPut(t *testing.T) { Put(\"k\") }\n",
		"app/app.go":          goApp(0),
		"README.md":           "# app\n",
		"canon/store.md":      compatDecision("OKF-0000000C0G01", "Store Decision", "store/store.go"),
	})
	for i := 1; i <= compatHistory; i++ {
		switch i % 3 {
		case 0:
			r.Commit("store: revision "+strconv.Itoa(i), map[string]string{
				"store/store.go":  goStore(i),
				"store/config.go": goConfig(i),
			})
		case 1:
			r.Commit("app: revision "+strconv.Itoa(i), map[string]string{"app/app.go": goApp(i)})
		default:
			r.Commit("docs: revision "+strconv.Itoa(i), map[string]string{"README.md": "# app\n\nRevision " + strconv.Itoa(i) + ".\n"})
		}
	}
	r.Stage(map[string]string{"store/store.go": goStore(compatHistory+1) + "\nfunc Delete(key string) { _ = key }\n"})
	return r.Root
}

// CompatJavaGradleRepo builds the Java fixture, laid out as a Gradle build with
// tests under src/test/java, and returns its root.
func CompatJavaGradleRepo(t testing.TB) string {
	t.Helper()
	const (
		store  = "src/main/java/com/acme/store/Store.java"
		config = "src/main/java/com/acme/store/StoreConfig.java"
		app    = "src/main/java/com/acme/app/App.java"
		test   = "src/test/java/com/acme/store/StoreTest.java"
	)
	r := NewGitRepo(t)
	r.Commit("seed the store module", map[string]string{
		".gitignore":      ".pyra/\n",
		"settings.gradle": "rootProject.name = 'acme'\n",
		"build.gradle":    "plugins { id 'java' }\n",
		store:             javaStore(0),
		config:            javaConfig(0),
		app:               javaApp(0),
		test:              "package com.acme.store;\n\nclass StoreTest {\n    void put() { new Store().put(\"k\"); }\n}\n",
		"README.md":       "# acme\n",
		"canon/store.md":  compatDecision("OKF-0000000C0J01", "Store Decision", store),
	})
	for i := 1; i <= compatHistory; i++ {
		switch i % 3 {
		case 0:
			r.Commit("store: revision "+strconv.Itoa(i), map[string]string{store: javaStore(i), config: javaConfig(i)})
		case 1:
			r.Commit("app: revision "+strconv.Itoa(i), map[string]string{app: javaApp(i)})
		default:
			r.Commit("docs: revision "+strconv.Itoa(i), map[string]string{"README.md": "# acme\n\nRevision " + strconv.Itoa(i) + ".\n"})
		}
	}
	r.Stage(map[string]string{store: javaStoreWithDelete(compatHistory + 1)})
	return r.Root
}

func compatDecision(id, title, governed string) string {
	return `---
schema_version: 1
id: ` + id + `
type: decision
---

# ` + title + `

## Status

Accepted

## Context

The file ` + governed + ` must keep every value in memory.

## Decision

We SHALL keep every value in memory.

## Consequences

Reads stay fast.
`
}

func goStore(rev int) string {
	return "package store\n\n// Revision " + strconv.Itoa(rev) + ".\n\nvar values = map[string]bool{}\n\nfunc Put(key string) { values[key] = true }\n\nfunc Get(key string) bool { return values[key] }\n"
}

func goConfig(rev int) string {
	return "package store\n\n// Capacity is the store size at revision " + strconv.Itoa(rev) + ".\nconst Capacity = " + strconv.Itoa(100+rev) + "\n"
}

func goApp(rev int) string {
	return "package app\n\nimport \"example.com/app/store\"\n\n// Run is revision " + strconv.Itoa(rev) + ".\nfunc Run() { store.Put(\"k\") }\n"
}

func javaStore(rev int) string {
	return "package com.acme.store;\n\nimport java.util.HashMap;\nimport java.util.Map;\n\n// Revision " + strconv.Itoa(rev) + ".\npublic class Store {\n    private final Map<String, Boolean> values = new HashMap<>();\n\n    public void put(String key) { values.put(key, true); }\n\n    public boolean get(String key) { return values.containsKey(key); }\n}\n"
}

func javaStoreWithDelete(rev int) string {
	return "package com.acme.store;\n\nimport java.util.HashMap;\nimport java.util.Map;\n\n// Revision " + strconv.Itoa(rev) + ".\npublic class Store {\n    private final Map<String, Boolean> values = new HashMap<>();\n\n    public void put(String key) { values.put(key, true); }\n\n    public boolean get(String key) { return values.containsKey(key); }\n\n    public void delete(String key) { values.remove(key); }\n}\n"
}

func javaConfig(rev int) string {
	return "package com.acme.store;\n\n// Capacity at revision " + strconv.Itoa(rev) + ".\npublic final class StoreConfig {\n    public static final int CAPACITY = " + strconv.Itoa(100+rev) + ";\n}\n"
}

func javaApp(rev int) string {
	return "package com.acme.app;\n\nimport com.acme.store.Store;\n\n// Revision " + strconv.Itoa(rev) + ".\npublic class App {\n    public void run() { new Store().put(\"k\"); }\n}\n"
}
