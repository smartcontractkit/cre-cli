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
