package quotas

import (
	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

func newOrg(runtimeContext *runtime.Context, flags *outputFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "org",
		Short: "Shows organization-level quotas",
		Long:  `Shows the quotas that apply to your whole organization.`,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return execute(cmd, runtimeContext, flags, ViewOrg, Options{})
		},
	}
}
