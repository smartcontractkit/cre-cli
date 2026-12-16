package simulate

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	rt "runtime"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/settings"
	"github.com/smartcontractkit/cre-cli/internal/testutil"
	"github.com/smartcontractkit/cre-cli/internal/testutil/metadatashape"
)

// TestSimulateExecutionMetadata runs a real Go workflow through the simulator and
// checks what cre.ExecutionMetadata hands it. The simulator may return placeholder
// values, but the type and structure must match what the production engine returns
// (see internal/testutil/metadatashape), or a workflow that works in simulation
// would break after deploy.
func TestSimulateExecutionMetadata(t *testing.T) {
	_, thisFile, _, _ := rt.Caller(0)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
	projectRoot := filepath.Join(repoRoot, "test", "test_project")
	absWorkflowPath, err := filepath.Abs(filepath.Join(projectRoot, "metadata_workflow"))
	require.NoError(t, err)

	// Run from the workflow dir so short relative paths (max 97 chars) work.
	prevWd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(absWorkflowPath))
	t.Cleanup(func() { _ = os.Chdir(prevWd) })
	t.Cleanup(func() { _ = os.Remove(filepath.Join(absWorkflowPath, "binary.wasm.br.b64")) })

	v := viper.New()
	v.Set("project-root", projectRoot)
	v.Set("non-interactive", true)
	v.Set("trigger-index", 0)
	v.Set("target", "staging-settings")

	var rpc settings.RpcEndpoint
	rpc.ChainName = "ethereum-testnet-sepolia"
	rpc.Url = "https://sepolia.infura.io/v3"
	v.Set("staging-settings."+settings.RpcsSettingName, []settings.RpcEndpoint{rpc})

	var workflowSettings settings.WorkflowSettings
	workflowSettings.UserWorkflowSettings.WorkflowName = "metadata-workflow"
	workflowSettings.WorkflowArtifactSettings.WorkflowPath = "main.go"
	workflowSettings.WorkflowArtifactSettings.ConfigPath = "config.json"

	runtimeCtx := &runtime.Context{
		Logger: testutil.NewTestLogger(),
		Viper:  v,
		Settings: &settings.Settings{
			Workflow: workflowSettings,
			User: settings.UserSettings{
				TargetName: "staging-settings",
				PrivateKeys: map[string]string{
					settings.EVM.Name: "88888845d8761ca4a8cefb324c89702f12114ffbd0c47222f12aac0ad6538888",
				},
			},
		},
	}

	handler := newHandler(runtimeCtx)
	inputs, err := handler.ResolveInputs(runtimeCtx.Viper, runtimeCtx.Settings)
	require.NoError(t, err)
	require.NoError(t, handler.ValidateInputs(inputs))

	var execErr error
	out := captureSimulateStdout(t, func() {
		execErr = handler.Execute(context.Background(), inputs)
	})
	require.NoError(t, execErr, "simulation failed:\n%s", out)

	// The workflow returns its metadata as a JSON string, printed under the result header.
	const header = "Workflow Simulation Result:"
	_, after, found := strings.Cut(out, header)
	require.True(t, found, "no simulation result in output:\n%s", out)

	var raw string
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(strings.SplitN(strings.TrimSpace(after), "\n", 2)[0])), &raw),
		"result is not a JSON string:\n%s", out)

	obj, err := metadatashape.Parse([]byte(raw))
	require.NoError(t, err)
	metadatashape.Require(t, obj) // exact keys, types and hex formats, executionID set

	// The simulator's documented placeholders. The shape above is the hard
	// contract; these pin the values the docs describe.
	assert.Equal(t, strings.Repeat("1", 64), obj[metadatashape.FieldWorkflowID], "workflowID placeholder")
	assert.Equal(t, strings.Repeat("a", 40), obj[metadatashape.FieldWorkflowOwner], "workflowOwner placeholder")
	assert.Equal(t, json.Number("1"), obj[metadatashape.FieldDonID], "donID placeholder")
	assert.Equal(t, json.Number("0"), obj[metadatashape.FieldDonF], "donF placeholder")
}

// captureSimulateStdout runs fn and returns what it printed to os.Stdout with ANSI
// styling removed. Not safe for parallel use: it swaps os.Stdout.
func captureSimulateStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	orig := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = orig })

	// Drain concurrently so a large simulation log cannot fill the pipe and block fn.
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	fn()

	require.NoError(t, w.Close())
	os.Stdout = orig
	return ansiPattern.ReplaceAllString(<-done, "")
}
