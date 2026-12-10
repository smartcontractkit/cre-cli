package quotas

import (
	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

func newRegistry(runtimeContext *runtime.Context, flags *outputFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "registry [registry-id]",
		Short: "Shows registry quotas",
		Long: `Shows, for each workflow registry available to your organization, how many
workflows are active against the limit of each DON family.

Pass a registry ID from ` + "`cre registry list`" + ` to show a single registry.`,
		Example: `  cre quotas registry
  cre quotas registry private
  cre quotas registry --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			registryID := ""
			if len(args) == 1 {
				registryID = args[0]
			}
			return execute(cmd, runtimeContext, flags, ViewRegistry, Options{RegistryID: registryID})
		},
	}
}
