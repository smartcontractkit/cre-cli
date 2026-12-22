package exporter

import (
	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/cmd/exporter/datadog"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

func New(runtimeContext *runtime.Context) *cobra.Command {
	cmd := &cobra.Command{
		Use:    "exporter",
		Short:  "Export workflow execution events",
		Hidden: true,
	}

	cmd.AddCommand(datadog.New(runtimeContext))

	return cmd
}
