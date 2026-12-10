package registry

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/cmd/registry/list"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

func New(runtimeContext *runtime.Context) *cobra.Command {
	registryCmd := &cobra.Command{
		Use:   "registry",
		Short: "Manages workflow registries",
		Long:  `The registry command lets you view and inspect the workflow registries available for your organization.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
			}
			return cmd.Help()
		},
	}

	registryCmd.AddCommand(list.New(runtimeContext))

	return registryCmd
}
