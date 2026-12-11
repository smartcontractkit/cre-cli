package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/cmd/workflow/simulate"
	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

// buildCommandPath constructs a minimal cobra command hierarchy so that
// cmd.CommandPath() returns the desired space-separated path string.
// The leaf (last segment) is returned.
func buildCommandPath(path ...string) *cobra.Command {
	root := &cobra.Command{Use: path[0]}
	parent := root
	for _, seg := range path[1:] {
		child := &cobra.Command{Use: seg}
		parent.AddCommand(child)
		parent = child
	}
	return parent
}

func TestIsRegistryRPCCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		path    []string
		wantRPC bool
	}{
		// Workflow lifecycle — must validate RPC (on-chain or nil registry).
		{"workflow deploy", []string{"cre", "workflow", "deploy"}, true},
		{"workflow pause", []string{"cre", "workflow", "pause"}, true},
		{"workflow activate", []string{"cre", "workflow", "activate"}, true},
		{"workflow delete", []string{"cre", "workflow", "delete"}, true},
		// Account key commands — always on-chain.
		{"account link-key", []string{"cre", "account", "link-key"}, true},
		{"account unlink-key", []string{"cre", "account", "unlink-key"}, true},
		// Other commands — must NOT trigger RPC validation.
		{"workflow simulate", []string{"cre", "workflow", "simulate"}, false},
		{"secrets create", []string{"cre", "secrets", "create"}, false},
		{"secrets list", []string{"cre", "secrets", "list"}, false},
		{"root cre", []string{"cre"}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := buildCommandPath(tc.path...)
			assert.Equal(t, tc.wantRPC, isRegistryRPCCommand(cmd),
				"isRegistryRPCCommand(%q)", cmd.CommandPath())
		})
	}
}

func TestIsLoginExempt(t *testing.T) {
	t.Parallel()

	// simulateCmd attaches the real simulate command under "cre workflow" so
	// the --broadcast flag is the one users actually pass.
	simulateCmd := func(t *testing.T, args ...string) *cobra.Command {
		t.Helper()
		sim := simulate.New(&runtime.Context{})
		buildCommandPath("cre", "workflow").AddCommand(sim)
		require.NoError(t, sim.ParseFlags(args))
		return sim
	}

	tests := []struct {
		name string
		cmd  func(t *testing.T) *cobra.Command
		want bool
	}{
		{"listed command", func(*testing.T) *cobra.Command { return buildCommandPath("cre", "workflow", "build") }, true},
		{"command that needs a login", func(*testing.T) *cobra.Command { return buildCommandPath("cre", "workflow", "deploy") }, false},
		{"broadcast simulation still needs a login", func(t *testing.T) *cobra.Command { return simulateCmd(t, "--broadcast") }, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := tc.cmd(t)
			assert.Equal(t, tc.want, IsLoginExempt(cmd), "IsLoginExempt(%q)", cmd.CommandPath())
		})
	}
}

// TestLoginExemptCommandsExist guards against a typo or a removed command in
// loginExemptCommands, which would otherwise silently stop exempting anything.
func TestLoginExemptCommandsExist(t *testing.T) {
	RootCmd.InitDefaultHelpCmd()
	RootCmd.InitDefaultCompletionCmd()

	for path := range loginExemptCommands {
		found, _, err := RootCmd.Find(strings.Fields(path)[1:])
		require.NoError(t, err, "could not resolve %q in the real command tree", path)
		assert.Equal(t, path, found.CommandPath(), "%q resolves to a different command", path)
	}
}

func TestRejectedCredentialSuggestions(t *testing.T) {
	t.Parallel()

	apiKey := rejectedCredentialSuggestions(&credentials.Credentials{AuthType: credentials.AuthTypeApiKey})
	assert.Contains(t, strings.Join(apiKey, " "), "CRE_API_KEY")

	for _, creds := range []*credentials.Credentials{nil, {AuthType: credentials.AuthTypeBearer}} {
		assert.Contains(t, strings.Join(rejectedCredentialSuggestions(creds), " "), "cre login")
	}
}
