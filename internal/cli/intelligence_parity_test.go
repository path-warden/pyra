package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasedputnam/pyra/internal/config"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/knowledge"
	"github.com/chasedputnam/pyra/internal/lifecycle"
	"github.com/chasedputnam/pyra/internal/mcp"
	"github.com/chasedputnam/pyra/internal/workspace"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func fixtureCommand(root string) *cobra.Command {
	command := &cobra.Command{Use: "fixture"}
	command.SetContext(context.Background())
	command.Flags().String("root", root, "")
	command.Flags().Bool("json", true, "")
	return command
}

func TestIntelligenceCLIAnnexBRoutesExist(t *testing.T) {
	manifest, err := intelligence.LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.CLI) != 49 {
		t.Fatalf("CLI fixture count = %d", len(manifest.CLI))
	}
	for _, entry := range manifest.CLI {
		if !entry.Routed() {
			continue // pending/blocked entries name planned routes
		}
		found := false
		for _, alternative := range strings.Split(entry.PyraRoute, ";") {
			fields := strings.Fields(strings.TrimSpace(alternative))
			if len(fields) == 0 || fields[0] != "pyra" {
				continue
			}
			var route []string
			for _, field := range fields[1:] {
				if strings.HasPrefix(field, "-") {
					break
				}
				route = append(route, field)
			}
			command, _, findErr := rootCmd.Find(route)
			if findErr == nil && command != rootCmd && (command.RunE != nil || command.Run != nil || command.HasSubCommands()) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s fixture %s has no executable route %q", entry.Kind, entry.FixtureID, entry.PyraRoute)
		}
	}
}

func invokeParityCommand(t *testing.T, root string, route []string, args []string, flags map[string]string, canceled bool) (string, bool) {
	t.Helper()
	command, _, err := rootCmd.Find(route)
	if err != nil || command == rootCmd || command.RunE == nil {
		t.Fatalf("route %v is not executable: %v", route, err)
	}
	if flag := command.Flags().Lookup("root"); flag != nil {
		if err = command.Flags().Set("root", root); err != nil {
			t.Fatal(err)
		}
	}
	jsonMode := command.Flags().Lookup("json") != nil
	if jsonMode {
		if err = command.Flags().Set("json", "true"); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range flags {
		if err = command.Flags().Set(name, value); err != nil {
			t.Fatalf("%v --%s: %v", route, name, err)
		}
	}
	ctx := context.Background()
	if canceled {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		cancel()
	}
	command.SetContext(ctx)
	if command.Args != nil {
		if err = command.Args(command, args); err != nil {
			t.Fatalf("%v arguments: %v", route, err)
		}
	}
	readPipe, writePipe, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	originalStdout := os.Stdout
	originalColorOutput := color.Output
	os.Stdout = writePipe
	color.Output = writePipe
	runErr := command.RunE(command, args)
	color.Output = originalColorOutput
	_ = writePipe.Close()
	os.Stdout = originalStdout
	output, readErr := io.ReadAll(readPipe)
	_ = readPipe.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if canceled && (errors.Is(runErr, context.Canceled) || errors.Is(runErr, fs.ErrClosed)) {
		return string(output), jsonMode
	}
	if runErr != nil {
		t.Fatalf("%v: %v", route, runErr)
	}
	return string(output), jsonMode
}

func TestIntelligenceCLIAnnexBBehavioralContracts(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("a.go", "package fixture\nfunc Entry() { Used() }\nfunc Used() {}\nfunc Unused() {}\n")
	write(filepath.Join(".okf", "config.yaml"), config.Render(config.Default()))
	coverageFile := write("coverage.info", "TN:\nSF:a.go\nDA:1,1\nend_of_record\n")

	covered := map[string]bool{}
	probe := func(name, route string, args []string, flags map[string]string) {
		t.Helper()
		output, jsonMode := invokeParityCommand(t, root, strings.Fields(route), args, flags, false)
		if strings.TrimSpace(output) == "" {
			t.Fatalf("%s produced no observable output", name)
		}
		if jsonMode && !json.Valid([]byte(output)) {
			t.Fatalf("%s produced invalid JSON: %q", name, output)
		}
		switch name {
		case "augment", "init", "update", "reindex":
			if !strings.Contains(output, `"operation"`) || !strings.Contains(output, `"revision"`) {
				t.Fatalf("%s lost refresh contract: %s", name, output)
			}
		case "search", "ask", "context", "symbol", "why", "decision":
			if !strings.Contains(output, `"provenance"`) || !strings.Contains(output, `"freshness"`) {
				t.Fatalf("%s lost provenance contract: %s", name, output)
			}
		case "status", "doctor":
			if !strings.Contains(output, `"available"`) || !strings.Contains(output, `"freshness"`) {
				t.Fatalf("%s lost status contract: %s", name, output)
			}
		case "login":
			if !strings.Contains(output, `"authenticated": true`) || !strings.Contains(output, `"expires_at"`) {
				t.Fatalf("login contract: %s", output)
			}
		case "logout", "whoami":
			if !strings.Contains(output, `"authenticated": false`) {
				t.Fatalf("%s contract: %s", name, output)
			}
		}
		covered[name] = true
	}

	probe("augment", "intel augment", []string{"a.go"}, nil)
	probe("init", "intel init", nil, nil)
	probe("delete", "intel delete", nil, nil)
	probe("generate-claude-md", "agents instructions claude", nil, nil)
	probe("costs", "intel costs", nil, nil)
	probe("update", "intel update", []string{"a.go"}, nil)
	probe("generate", "intel knowledge generate", nil, nil)
	model, err := knowledge.NewStore(root).Load()
	if err != nil || len(model.Pages) == 0 {
		t.Fatalf("generated knowledge fixture: pages=%d error=%v", len(model.Pages), err)
	}
	page := model.Pages[0].ID
	probe("dead-code", "dead-code", []string{root}, nil)
	probe("health", "health", []string{root}, nil)
	probe("risk", "risk", nil, map[string]string{"store": root})
	probe("decision", "intel decisions evidence", []string{"Entry"}, nil)
	probe("coverage", "intel coverage import", []string{coverageFile}, nil)
	probe("impacted-tests", "intel impacted-tests", []string{"a.go:1-1"}, nil)
	probe("search", "intel search", []string{"Entry"}, nil)
	probe("ask", "intel ask", []string{"Entry"}, nil)
	probe("context", "intel context", []string{"Entry"}, nil)
	probe("symbol", "intel symbol", []string{"Entry"}, nil)
	probe("why", "intel why", []string{"Entry"}, nil)
	probe("distill", "intel distill", []string{"echo", "fixture"}, nil)
	probe("expand", "intel knowledge expand", []string{page}, nil)
	probe("saved", "intel saved", nil, nil)
	probe("security", "intel security scan", nil, nil)
	probe("corrections", "intel knowledge corrections", nil, nil)

	probe("export", "intel knowledge export", []string{page}, nil)
	probe("hook", "hooks status", nil, map[string]string{"store": root})
	probe("agents", "agents list", nil, nil)
	probe("uninstall", "intel uninstall", nil, nil)
	probe("status", "status", nil, nil)
	probe("doctor", "doctor", nil, nil)
	t.Run("watch", func(t *testing.T) {
		invokeParityCommand(t, root, []string{"intel", "watch"}, nil, nil, true)
	})
	covered["watch"] = true
	for _, name := range []string{"serve", "mcp"} {
		t.Run(name, func(t *testing.T) {
			server, serverErr := newStdioServer(root, "", 0, "all")
			if serverErr != nil {
				t.Fatal(serverErr)
			}
			defer func() { _ = server.Close() }()
			manifest, manifestErr := intelligence.LoadParityManifest()
			if manifestErr != nil {
				t.Fatal(manifestErr)
			}
			for _, tool := range manifest.MCP {
				if tool.Routed() && !mcp.IsOptIn(tool.RepowiseName) && !server.HasTool(tool.RepowiseName) {
					t.Fatalf("stdio server missing %s", tool.RepowiseName)
				}
			}
		})
		covered[name] = true
	}
	probe("reindex", "intel reindex", nil, nil)
	probe("restyle", "intel knowledge style", []string{page}, nil)
	probe("wiki-styles", "intel knowledge styles", nil, nil)
	probe("whats-new", "whats-new", nil, nil)
	probe("telemetry", "telemetry status", nil, nil)
	probe("login", "auth login", nil, nil)
	probe("logout", "auth logout", nil, nil)
	probe("whoami", "auth whoami", nil, nil)
	probe("workspace", "workspace create", nil, nil)
	probe("workspace scan", "workspace scan", nil, nil)
	probe("workspace diagnostics", "workspace diagnostics", nil, nil)
	probe("workspace check", "workspace check", nil, nil)

	manifest, err := intelligence.LoadParityManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range manifest.CLI {
		if entry.Routed() && !covered[entry.RepowiseName] {
			t.Errorf("fixture %s has no behavioral contract", entry.FixtureID)
		}
	}
}

func TestIntelligenceCLIPersistentOperations(t *testing.T) {
	root := t.TempDir()
	command := fixtureCommand(root)
	if err := telemetryRun(func() *bool { value := true; return &value }())(command, nil); err != nil {
		t.Fatal(err)
	}
	if lifecycle.NewPersistentTelemetry(root, nil).Status() != lifecycle.TelemetryEnabled {
		t.Fatal("telemetry consent did not persist")
	}
	if err := os.WriteFile(filepath.Join(root, "coverage.info"), []byte("TN:\nSF:a.go\nDA:1,1\nend_of_record\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := coverageImportRun(command, []string{filepath.Join(root, "coverage.info")}); err != nil {
		t.Fatal(err)
	}
	if err := coverageReportRun(command, nil); err != nil {
		t.Fatal(err)
	}
	member := filepath.Join(root, "member")
	if err := os.MkdirAll(member, 0700); err != nil {
		t.Fatal(err)
	}
	if err := workspaceRun("create")(command, nil); err != nil {
		t.Fatal(err)
	}
	if err := workspaceRun("add")(command, []string{"member", member}); err != nil {
		t.Fatal(err)
	}
	manifest, err := workspace.Load(workspaceManifestPath(root))
	if err != nil || len(manifest.Repositories) != 1 || manifest.Repositories[0].Identity.Name != "member" {
		t.Fatalf("workspace membership did not persist: %#v %v", manifest, err)
	}
	credentials, err := credentialPath(root)
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(root, credentials)
	if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		t.Fatalf("credentials were placed in repository: %s", credentials)
	}
}
