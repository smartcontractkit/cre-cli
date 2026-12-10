package simulate

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/chainlink-common/pkg/beholder"
	"github.com/smartcontractkit/chainlink-common/pkg/logger"
	protoevents "github.com/smartcontractkit/chainlink-protos/workflows/go/events"
	workflowevents "github.com/smartcontractkit/chainlink/v2/core/services/workflows/events"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// emitThroughWriter drives the engine's real event emitter into a real beholder writer client
// backed by a telemetryWriter, which is the path production simulate uses, and returns what the
// writer printed to stdout with ANSI styling removed. Going through the real emitter means the
// test fails if the engine changes the entity names or wire format the writer depends on.
//
// Not safe for parallel use: it swaps os.Stdout.
func emitThroughWriter(t *testing.T, verbose bool, emit func(ctx context.Context, e *workflowevents.Emitter)) string {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	origStdout := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = origStdout })

	writer := &telemetryWriter{lggr: logger.Nop(), verbose: verbose, simLogger: NewSimulationLogger(verbose)}
	client, err := beholder.NewWriterClient(writer)
	require.NoError(t, err)
	require.NoError(t, client.Start(t.Context()))

	emit(t.Context(), workflowevents.NewEmitter(client.Emitter, workflowevents.WithNoDurableEmit()))
	require.NoError(t, client.Close())

	require.NoError(t, w.Close())
	os.Stdout = origStdout
	out, err := io.ReadAll(r)
	require.NoError(t, err)
	return ansiPattern.ReplaceAllString(string(out), "")
}

func TestTelemetryWriterPrintsEngineEvents(t *testing.T) {
	labels := map[string]string{}
	const executionID = "exec-123"

	t.Run("user log lines are printed without verbose", func(t *testing.T) {
		out := emitThroughWriter(t, false, func(ctx context.Context, e *workflowevents.Emitter) {
			require.NoError(t, e.EmitUserLogs(ctx, labels, []*protoevents.LogLine{
				{Message: "Getting native balances"},
				{Message: "fetching por"},
			}, executionID))
		})

		assert.Contains(t, out, "[USER LOG]")
		assert.Contains(t, out, "Getting native balances")
		assert.Contains(t, out, "fetching por")
	})

	t.Run("lifecycle events are hidden without verbose", func(t *testing.T) {
		out := emitThroughWriter(t, false, func(ctx context.Context, e *workflowevents.Emitter) {
			require.NoError(t, e.EmitExecutionStartedEvent(ctx, labels, "trigger-1", executionID))
			require.NoError(t, e.EmitCapabilityStartedEvent(ctx, labels, executionID, "evm@1.0.0", "1", "ReadContract"))
		})

		assert.Empty(t, out)
	})

	t.Run("workflow started and finished are printed with verbose", func(t *testing.T) {
		out := emitThroughWriter(t, true, func(ctx context.Context, e *workflowevents.Emitter) {
			require.NoError(t, e.EmitExecutionStartedEvent(ctx, labels, "trigger-1", executionID))
			require.NoError(t, e.EmitExecutionFinishedEvent(ctx, labels, "completed", executionID, nil, 0, logger.Nop()))
		})

		assert.Contains(t, out, "WorkflowExecutionStarted")
		assert.Contains(t, out, "TriggerID: trigger-1")
		assert.Contains(t, out, "WorkflowExecutionID: "+executionID)
		assert.Contains(t, out, "WorkflowExecutionFinished - Status: SUCCESS")
	})

	t.Run("errored workflow is reported as failed", func(t *testing.T) {
		out := emitThroughWriter(t, true, func(ctx context.Context, e *workflowevents.Emitter) {
			require.NoError(t, e.EmitExecutionFinishedEvent(ctx, labels, "errored", executionID, errors.New("boom"), 0, logger.Nop()))
		})

		assert.Contains(t, out, "WorkflowExecutionFinished - Status: FAILED")
	})

	t.Run("capability steps are printed with verbose", func(t *testing.T) {
		out := emitThroughWriter(t, true, func(ctx context.Context, e *workflowevents.Emitter) {
			require.NoError(t, e.EmitCapabilityStartedEvent(ctx, labels, executionID, "evm@1.0.0", "1", "ReadContract"))
			require.NoError(t, e.EmitCapabilityFinishedEvent(ctx, labels, executionID, "evm@1.0.0", "1", "completed", "ReadContract", nil))
		})

		assert.Contains(t, out, "step[1]   Capability: evm@1.0.0 - STARTED")
		assert.Contains(t, out, "step[1]   Capability: evm@1.0.0 - SUCCESS")
	})

	t.Run("a failed capability downgrades a completed workflow to failed", func(t *testing.T) {
		out := emitThroughWriter(t, true, func(ctx context.Context, e *workflowevents.Emitter) {
			require.NoError(t, e.EmitCapabilityFinishedEvent(ctx, labels, executionID, "evm@1.0.0", "1", "errored", "WriteReport", errors.New("revert")))
			require.NoError(t, e.EmitExecutionFinishedEvent(ctx, labels, "completed", executionID, nil, 0, logger.Nop()))
		})

		assert.Contains(t, out, "Capability: evm@1.0.0 - FAILED")
		assert.Contains(t, out, "WorkflowExecutionFinished - Status: FAILED")
	})

	t.Run("first step with unparsable step ref renders as step 0", func(t *testing.T) {
		out := emitThroughWriter(t, true, func(ctx context.Context, e *workflowevents.Emitter) {
			// The emitter maps a non-numeric step ref to -1, which the writer shows as 0.
			require.NoError(t, e.EmitCapabilityStartedEvent(ctx, labels, executionID, "trigger@1.0.0", "trigger", "Trigger"))
		})

		assert.Contains(t, out, "step[0]   Capability: trigger@1.0.0 - STARTED")
	})
}
