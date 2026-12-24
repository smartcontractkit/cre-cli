//go:build wasip1

package main

import (
	"encoding/json"
	"log/slog"

	"github.com/smartcontractkit/cre-sdk-go/capabilities/scheduler/cron"
	"github.com/smartcontractkit/cre-sdk-go/cre"
	"github.com/smartcontractkit/cre-sdk-go/cre/wasm"
)

type Config struct {
	Schedule string `json:"schedule"`
}

// metadata is what the workflow returns, with the field names the TypeScript SDK uses. It is
// read by TestSimulateExecutionMetadata in cmd/workflow/simulate.
type metadata struct {
	WorkflowID    string `json:"workflowID"`
	ExecutionID   string `json:"executionID"`
	WorkflowOwner string `json:"workflowOwner"`
	DonID         uint32 `json:"donID"`
	DonF          uint32 `json:"donF"`
}

func InitWorkflow(config *Config, logger *slog.Logger, secretsProvider cre.SecretsProvider) (cre.Workflow[*Config], error) {
	return cre.Workflow[*Config]{
		cre.Handler(cron.Trigger(&cron.Config{Schedule: config.Schedule}), onCronTrigger),
	}, nil
}

// onCronTrigger returns the execution metadata as a JSON string so a test can
// check what the simulator hands to a workflow.
func onCronTrigger(config *Config, runtime cre.Runtime, _ *cron.Payload) (string, error) {
	m := cre.ExecutionMetadata(runtime)
	b, err := json.Marshal(metadata{
		WorkflowID:    m.WorkflowID,
		ExecutionID:   m.ExecutionID,
		WorkflowOwner: m.WorkflowOwner,
		DonID:         m.DonID,
		DonF:          m.DonF,
	})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func main() {
	wasm.NewRunner(cre.ParseJSON[Config]).Run(InitWorkflow)
}
