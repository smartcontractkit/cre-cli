package registry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/cmd/registry"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
)

func TestRegistrySubcommands(t *testing.T) {
	cmd := registry.New(&runtime.Context{})

	names := make([]string, 0, len(cmd.Commands()))
	for _, sub := range cmd.Commands() {
		names = append(names, sub.Name())
	}

	require.Equal(t, []string{"list"}, names, "quotas moved to the top-level cre quotas command")
}

func TestRegistryRejectsRemovedQuotasCommand(t *testing.T) {
	cmd := registry.New(&runtime.Context{})
	cmd.SetArgs([]string{"quotas"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	err := cmd.Execute()

	require.ErrorContains(t, err, `unknown command "quotas"`)
}
