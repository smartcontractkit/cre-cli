package datadog

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/ui"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

type ToggleInputs struct {
	Enabled      bool
	OutputFormat string
}

func (h *Handler) ExecuteToggle(ctx context.Context, in ToggleInputs) error {
	if err := h.requireAdminLogin(); err != nil {
		return err
	}

	spinner := ui.NewSpinner()
	spinner.Start("Updating Datadog destination...")
	d, err := h.api.SetEnabled(ctx, in.Enabled)
	spinner.Stop()
	if err != nil {
		return friendlyError(err)
	}

	headline := "Datadog export disabled"
	if in.Enabled {
		headline = "Datadog export enabled"
	}
	return h.printDestination(d, in.OutputFormat, headline)
}

func newToggleCmd(runtimeContext *runtime.Context, enable bool) *cobra.Command {
	var outputFormat string
	var jsonFlag bool

	use, short, long := "disable", "Turn Datadog export off", "Turn Datadog export off. The stored API key is kept."
	if enable {
		use, short, long = "enable", "Turn Datadog export on", "Turn Datadog export on. Delivery is best effort: events can be lost or duplicated."
	}

	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Long:    long,
		Example: "cre exporter datadog " + use,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := workflowresolve.ResolveOutputFormat(outputFormat, jsonFlag)
			if err != nil {
				return err
			}
			return NewHandler(runtimeContext, cmd.InOrStdin()).ExecuteToggle(cmd.Context(), ToggleInputs{
				Enabled:      enable,
				OutputFormat: format,
			})
		},
	}
	addOutputFlags(cmd, &outputFormat, &jsonFlag)
	return cmd
}
