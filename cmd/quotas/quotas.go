package quotas

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
	"github.com/smartcontractkit/cre-cli/internal/quota"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

func New(runtimeContext *runtime.Context) *cobra.Command {
	flags := &outputFlags{}

	cmd := &cobra.Command{
		Use:   "quotas",
		Short: "Shows your organization's service quotas and usage",
		Long: `Shows how much of your organization's service quotas you are using.

The default view covers organization, registry, and workflow-owner quotas. Use a
subcommand to show one scope.

Run ` + "`cre registry list`" + ` to see the registry IDs.

To request a higher limit, see ` + quota.ServiceQuotasURL + `.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return execute(cmd, runtimeContext, flags, ViewSummary, Options{})
		},
	}

	cmd.PersistentFlags().StringVar(&flags.output, "output", "", `Output format: "json" prints the quotas as JSON to stdout`)
	cmd.PersistentFlags().BoolVar(&flags.json, "json", false, "Output as JSON (shorthand for --output=json)")

	cmd.AddCommand(newOrg(runtimeContext, flags))
	cmd.AddCommand(newRegistry(runtimeContext, flags))
	cmd.AddCommand(newOwners(runtimeContext, flags))

	return cmd
}

type outputFlags struct {
	output string
	json   bool
}

func execute(cmd *cobra.Command, runtimeContext *runtime.Context, flags *outputFlags, view View, opts Options) error {
	format, err := workflowresolve.ResolveOutputFormat(flags.output, flags.json)
	if err != nil {
		return err
	}
	if runtimeContext.TenantContext == nil {
		return fmt.Errorf("user context not available — run `cre login` and retry")
	}

	h := NewHandler(
		graphqlclient.New(runtimeContext.Credentials, runtimeContext.EnvironmentSet, runtimeContext.Logger),
		runtimeContext.TenantContext,
		runtimeContext.OrgID,
	)
	return h.Execute(cmd.Context(), view, opts, format)
}
