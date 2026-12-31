package datadog

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/ui"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

type GetInputs struct {
	OutputFormat string
}

func (h *Handler) ExecuteGet(ctx context.Context, in GetInputs) error {
	if err := h.requireAdminLogin(); err != nil {
		return err
	}

	spinner := ui.NewSpinner()
	spinner.Start("Fetching Datadog destination...")
	d, err := h.api.Get(ctx)
	spinner.Stop()
	if err != nil {
		return friendlyError(err)
	}

	if d == nil {
		if in.OutputFormat == workflowresolve.OutputFormatJSON {
			fmt.Println("null")
			return nil
		}
		ui.Line()
		ui.Warning("No Datadog destination is configured")
		ui.Dim("Run: cre exporter datadog set --site <site>")
		ui.Line()
		return nil
	}
	return h.printDestination(d, in.OutputFormat, "")
}

func newGetCmd(runtimeContext *runtime.Context) *cobra.Command {
	var outputFormat string
	var jsonFlag bool

	cmd := &cobra.Command{
		Use:     "get",
		Aliases: []string{"show"},
		Short:   "Show the Datadog export destination",
		Example: "cre exporter datadog get\n" +
			"  cre exporter datadog get --json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := workflowresolve.ResolveOutputFormat(outputFormat, jsonFlag)
			if err != nil {
				return err
			}
			return NewHandler(runtimeContext, cmd.InOrStdin()).ExecuteGet(cmd.Context(), GetInputs{OutputFormat: format})
		},
	}
	addOutputFlags(cmd, &outputFormat, &jsonFlag)
	return cmd
}
