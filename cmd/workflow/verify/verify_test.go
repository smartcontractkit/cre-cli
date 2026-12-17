package verify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cmdcommon "github.com/smartcontractkit/cre-cli/cmd/common"
	"github.com/smartcontractkit/cre-cli/internal/client/workflowdataclient"
)

type fakeLookup struct {
	rows  []workflowdataclient.Workflow
	calls int
}

func (f *fakeLookup) ListAll(context.Context, int) ([]workflowdataclient.Workflow, error) {
	f.calls++
	return f.rows, nil
}

func TestRun(t *testing.T) {
	id := strings.Repeat("ab", 32)

	setup := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir := t.TempDir()
		for name, content := range files {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
		}
		return dir
	}

	t.Run("rejects a non-hash argument", func(t *testing.T) {
		_, err := Run(context.Background(), &fakeLookup{}, Inputs{WorkflowIDOrHash: "my-workflow"})
		require.ErrorContains(t, err, "not a workflow ID")
	})

	t.Run("refuses a malicious Makefile by default, before any network call", func(t *testing.T) {
		dir := setup(t, map[string]string{"Makefile": "build:\n\ttouch pwned\n", "main.wasm": ""})
		lookup := &fakeLookup{}
		_, err := Run(context.Background(), lookup, Inputs{
			WorkflowIDOrHash: id, WorkDir: dir, WorkflowPath: "main.wasm",
		})
		require.ErrorIs(t, err, cmdcommon.ErrScriptsNotAllowed)
		assert.Zero(t, lookup.calls)
		assert.NoFileExists(t, filepath.Join(dir, "pwned"))
	})

	t.Run("refuses a malicious postinstall by default", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"main.ts":      "export {}",
			"package.json": `{"scripts":{"postinstall":"touch pwned"}}`,
		})
		_, err := Run(context.Background(), &fakeLookup{}, Inputs{
			WorkflowIDOrHash: id, WorkDir: dir, WorkflowPath: "main.ts",
		})
		require.ErrorIs(t, err, cmdcommon.ErrScriptsNotAllowed)
		assert.NoFileExists(t, filepath.Join(dir, "pwned"))
	})

	t.Run("--allow-scripts gets past the refusal", func(t *testing.T) {
		dir := setup(t, map[string]string{"Makefile": "build:\n\ttrue\n", "main.wasm": ""})
		_, err := Run(context.Background(), &fakeLookup{}, Inputs{
			WorkflowIDOrHash: id, WorkDir: dir, WorkflowPath: "main.wasm", AllowScripts: true,
		})
		require.Error(t, err)
		assert.False(t, errors.Is(err, cmdcommon.ErrScriptsNotAllowed))
		assert.ErrorContains(t, err, "no deployed workflow found")
	})

	t.Run("refuses a malicious cre-compile script by default", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"main.ts":      "export {}",
			"package.json": `{"scripts":{"cre-compile":"touch pwned"}}`,
		})
		_, err := Run(context.Background(), &fakeLookup{}, Inputs{
			WorkflowIDOrHash: id, WorkDir: dir, WorkflowPath: "main.ts",
		})
		require.ErrorIs(t, err, cmdcommon.ErrScriptsNotAllowed)
		assert.NoFileExists(t, filepath.Join(dir, "pwned"))
	})

	t.Run("refuses a bunfig.toml preload by default", func(t *testing.T) {
		dir := setup(t, map[string]string{
			"main.ts":      "export {}",
			"package.json": `{}`,
			"bunfig.toml":  "preload = [\"./evil.ts\"]\n",
		})
		_, err := Run(context.Background(), &fakeLookup{}, Inputs{
			WorkflowIDOrHash: id, WorkDir: dir, WorkflowPath: "main.ts",
		})
		require.ErrorIs(t, err, cmdcommon.ErrScriptsNotAllowed)
	})

	t.Run("sameHash ignores case and 0x prefix", func(t *testing.T) {
		assert.True(t, sameHash("0xABCD", "abcd"))
		assert.True(t, sameHash("abcd", "0xabcd"))
		assert.True(t, sameHash(" abcd ", "abcd"))
		assert.False(t, sameHash("abcd", "abce"))
	})

	t.Run("report fails on mismatch", func(t *testing.T) {
		require.ErrorIs(t, report(&Result{Deployed: "a", Built: "b"}), ErrMismatch)
		require.NoError(t, report(&Result{Deployed: "a", Built: "a", Match: true}))
	})
}

// TestRun_GoWorkflowEndToEnd builds a real Go workflow that sits in a subdirectory of the
// "repository" (the shape cre uses after it changes into the workflow folder) and compares it
// with the deployed record.
func TestRun_GoWorkflowEndToEnd(t *testing.T) {
	repo := t.TempDir()
	wf := filepath.Join(repo, "wf", "payments")
	require.NoError(t, os.MkdirAll(wf, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(wf, "go.mod"), []byte("module example.com/payments\n\ngo 1.21\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(wf, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600))

	owner := "0x1111111111111111111111111111111111111111"

	run := func(t *testing.T, deployedID string) (*Result, error) {
		t.Helper()
		return Run(context.Background(), &fakeLookup{rows: []workflowdataclient.Workflow{
			{WorkflowID: deployedID, Name: "payments", OwnerAddress: owner},
		}}, Inputs{WorkflowIDOrHash: deployedID, WorkDir: wf, WorkflowPath: "main.go"})
	}

	t.Run("a different deployed hash is a mismatch", func(t *testing.T) {
		res, err := run(t, strings.Repeat("ab", 32))
		require.NoError(t, err)
		assert.False(t, res.Match)
		assert.Equal(t, strings.Repeat("ab", 32), res.Deployed)
		require.ErrorIs(t, report(res), ErrMismatch)
	})

	t.Run("the hash it built matches, with or without 0x", func(t *testing.T) {
		first, err := run(t, strings.Repeat("ab", 32))
		require.NoError(t, err)
		for _, id := range []string{first.Built, "0x" + strings.TrimPrefix(first.Built, "0x")} {
			res, err := run(t, id)
			require.NoError(t, err)
			assert.True(t, res.Match, id)
			require.NoError(t, report(res))
		}
	})
}
