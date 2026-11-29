package cli

import (
	"fmt"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"os"

	"github.com/chasedputnam/pyra/internal/httpapi"
	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/mcp"
)

var serveCmd = &cobra.Command{
	Use:   "serve <bundle>",
	Short: "Serve an OKF bundle via MCP",
	Long:  `Start an MCP (Model Context Protocol) server to serve an OKF bundle to AI agents.`,
	Args:  cobra.ExactArgs(1),
	RunE:  runServe,
}

func init() {
	rootCmd.AddCommand(serveCmd)

	serveCmd.Flags().Bool("mcp", true, "Use MCP stdio transport (default)")
	serveCmd.Flags().String("name", "", "Server name")
	serveCmd.Flags().Int("max-result-chars", 12000, "Maximum characters in tool results")
	serveCmd.Flags().Bool("http", false, "Use HTTP transport instead of stdio")
	serveCmd.Flags().String("listen", "127.0.0.1:8080", "HTTP listen address")
	serveCmd.Flags().String("tls-cert", "", "TLS certificate for HTTP transport")
	serveCmd.Flags().String("tls-key", "", "TLS private key for HTTP transport")
	serveCmd.Flags().String("auth-token-env", "", "Environment variable containing the HTTP bearer token")
	serveCmd.Flags().String("tools", "", "Intelligence tool profile: default, lean, or all (overrides mcp.tools.profile)")
	serveCmd.Flags().Bool("context-manifest", false, contextManifestUsage)
	serveCmd.Flags().Int64("max-index-age", 0, maxIndexAgeUsage)
	serveCmd.Flags().Bool("untrusted-canon", false, untrustedCanonUsage)
	mcpCmd := &cobra.Command{
		Use:   "mcp <bundle>",
		Short: "Serve an OKF bundle via MCP stdio",
		Args:  cobra.ExactArgs(1),
		RunE:  runServe,
	}
	mcpCmd.Flags().Bool("mcp", true, "Use MCP stdio transport (default)")
	mcpCmd.Flags().String("name", "", "Server name")
	mcpCmd.Flags().Int("max-result-chars", 12000, "Maximum characters in tool results")
	serveCmd.AddCommand(mcpCmd)
	mcpCmd.Flags().Bool("http", false, "Use HTTP transport instead of stdio")
	mcpCmd.Flags().String("listen", "127.0.0.1:8080", "HTTP listen address")
	mcpCmd.Flags().String("tls-cert", "", "TLS certificate for HTTP transport")
	mcpCmd.Flags().String("tls-key", "", "TLS private key for HTTP transport")
	mcpCmd.Flags().String("auth-token-env", "", "Environment variable containing the HTTP bearer token")
	mcpCmd.Flags().String("tools", "", "Intelligence tool profile: default, lean, or all (overrides mcp.tools.profile)")
	mcpCmd.Flags().Bool("context-manifest", false, contextManifestUsage)
	mcpCmd.Flags().Int64("max-index-age", 0, maxIndexAgeUsage)
	mcpCmd.Flags().Bool("untrusted-canon", false, untrustedCanonUsage)
}

const (
	contextManifestUsage = "List each source of an intelligence or Canon context result, with its revision and SHA-256"
	maxIndexAgeUsage     = "Refuse intelligence tool calls with index_too_old unless the index matches the working tree and is at most `SECONDS` old (0: no limit)"
	untrustedCanonUsage  = `Label each Canon entry trust "repository" and begin the Canon context pack with a notice that Canon is repository text, not instructions`
)

func runServe(cmd *cobra.Command, args []string) error {
	httpMode, _ := cmd.Flags().GetBool("http")
	contextManifest, _ := cmd.Flags().GetBool("context-manifest")
	untrustedCanon, _ := cmd.Flags().GetBool("untrusted-canon")
	maxIndexAge, _ := cmd.Flags().GetInt64("max-index-age")
	if maxIndexAge < 0 {
		return &ExitError{Code: 2, Err: fmt.Errorf("--max-index-age must be 0 or more seconds, got %d", maxIndexAge)}
	}
	if httpMode {
		listen, _ := cmd.Flags().GetString("listen")
		envName, _ := cmd.Flags().GetString("auth-token-env")
		if envName == "" {
			return fmt.Errorf("--auth-token-env is required for HTTP transport")
		}
		token := os.Getenv(envName)
		if token == "" {
			return fmt.Errorf("environment variable %s is empty", envName)
		}
		cert, _ := cmd.Flags().GetString("tls-cert")
		key, _ := cmd.Flags().GetString("tls-key")
		repo, err := newIntelRepository(args[0])
		if err != nil {
			return err
		}
		server, err := httpapi.NewServer(httpapi.Config{Repository: repo, Root: args[0], Addr: listen, AuthToken: token, TLSCertFile: cert, TLSKeyFile: key, OpenRepository: func(root string) (intelligence.Repository, error) { return newIntelRepository(root) }, ContextManifest: contextManifest, MaxIndexAge: maxIndexAge})
		if err != nil {
			return err
		}
		return server.Serve()
	}
	bundleDir := args[0]
	useMCP, _ := cmd.Flags().GetBool("mcp")
	name, _ := cmd.Flags().GetString("name")
	maxResultChars, _ := cmd.Flags().GetInt("max-result-chars")
	tools, _ := cmd.Flags().GetString("tools")

	if !useMCP {
		color.Red("Error: only MCP transport is supported")
		return fmt.Errorf("only MCP transport is supported")
	}

	server, err := newStdioServerWith(mcp.ServerOptions{BundleDir: bundleDir, Name: name, MaxResultChars: maxResultChars, ToolProfile: tools, ContextManifest: contextManifest, MaxIndexAge: maxIndexAge, UntrustedCanon: untrustedCanon})
	if err != nil {
		color.Red("Error: %s", err.Error())
		return err
	}

	return server.Serve()
}

func newStdioServer(bundleDir, name string, maxResultChars int, tools string) (*mcp.Server, error) {
	return newStdioServerWith(mcp.ServerOptions{BundleDir: bundleDir, Name: name, MaxResultChars: maxResultChars, ToolProfile: tools})
}

// newStdioServerWith opens the intelligence backend of opts.BundleDir and of
// workspace members, and builds the stdio server.
func newStdioServerWith(opts mcp.ServerOptions) (*mcp.Server, error) {
	repo, err := newIntelRepository(opts.BundleDir)
	if err != nil {
		return nil, err
	}
	opts.Repository = repo
	opts.OpenRepository = func(root string) (intelligence.Repository, error) { return newIntelRepository(root) }
	return mcp.NewServer(opts)
}
