package quotas

import (
	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

func newOwners(runtimeContext *runtime.Context, flags *outputFlags) *cobra.Command {
	var owner string

	cmd := &cobra.Command{
		Use:   "owners",
		Short: "Shows workflow-owner quotas",
		Long: `Shows the quotas that apply to each workflow owner in your on-chain registries,
and how many workflows each owner is running against their limit.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return execute(cmd, runtimeContext, flags, ViewOwners, Options{Owner: owner})
		},
	}

	cmd.Flags().StringVar(&owner, "owner", "", "Show only this workflow owner address")
	return cmd
}
