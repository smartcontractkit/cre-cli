package quotas

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/smartcontractkit/cre-cli/internal/client/registryquotaclient"
	"github.com/smartcontractkit/cre-cli/internal/quota"
	"github.com/smartcontractkit/cre-cli/internal/tenantctx"
	"github.com/smartcontractkit/cre-cli/internal/ui"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

// View selects which part of the snapshot a command renders.
type View int

const (
	ViewSummary View = iota
	ViewOrg
	ViewRegistry
	ViewOwners
)

// Options holds the selectors for one invocation.
type Options struct {
	RegistryID string
	Owner      string
}

// Handler fetches service quotas and renders them against the cached user context.
type Handler struct {
	client        registryquotaclient.Executor
	tenantContext *tenantctx.EnvironmentContext
	orgID         string
}

// NewHandler creates a Handler; it is used by tests to inject a GraphQL client.
func NewHandler(client registryquotaclient.Executor, tenantContext *tenantctx.EnvironmentContext, orgID string) *Handler {
	return &Handler{client: client, tenantContext: tenantContext, orgID: orgID}
}

func (h *Handler) Execute(ctx context.Context, view View, opts Options, format string) error {
	if opts.RegistryID != "" && findRegistry(h.tenantContext.Registries, opts.RegistryID) == nil {
		return fmt.Errorf("unknown registry %q; valid IDs: %s", opts.RegistryID, strings.Join(registryIDs(h.tenantContext.Registries), ", "))
	}

	spinner := ui.NewSpinner()
	spinner.Start("Fetching quotas...")
	limits, err := registryquotaclient.Fetch(ctx, h.client)
	spinner.Stop()

	// A partial result is rendered with unreadable quotas shown as unavailable; any
	// other error means there is nothing to show.
	var partial *registryquotaclient.PartialError
	if err != nil && !errors.As(err, &partial) {
		return err
	}

	failed := map[quota.Key]bool{}
	if partial != nil {
		for _, key := range registryquotaclient.FailedQuotaKeys(partial) {
			failed[quota.Key(key)] = true
		}
	}

	snapshot := quota.Build(h.orgID, limits, h.tenantContext.Registries, failed)
	warnings := []string{}
	if partial != nil {
		warnings = append(warnings, partial.Error())
	}

	if format == workflowresolve.OutputFormatJSON {
		return writeReport(rowsForView(snapshot, view, opts, h.tenantContext.Registries), h.orgID, warnings)
	}
	render(snapshot, view, opts, warnings)
	return nil
}

func rowsForView(snapshot quota.Snapshot, view View, opts Options, registries []*tenantctx.Registry) []quota.Row {
	switch view {
	case ViewOrg:
		return filterRows(snapshot.Rows, func(row quota.Row) bool {
			return row.Key == quota.KeyLinkedOwners
		})
	case ViewRegistry:
		return registryRows(snapshot.Rows, opts.RegistryID, registries)
	case ViewOwners:
		return ownerRows(snapshot.Rows, opts.Owner)
	default:
		return snapshot.Rows
	}
}

func registryRows(rows []quota.Row, registryID string, registries []*tenantctx.Registry) []quota.Row {
	if registryID == "" {
		return filterRows(rows, func(row quota.Row) bool {
			return row.Key == quota.KeyPrivateWorkflow || row.Key == quota.KeyOnchainWorkflow
		})
	}
	if registryID == "private" {
		return filterRows(rows, func(row quota.Row) bool {
			return row.Key == quota.KeyPrivateWorkflow
		})
	}

	registry := findRegistry(registries, registryID)
	if registry == nil {
		return []quota.Row{}
	}
	chainName := strings.TrimPrefix(registry.ID, "onchain:")
	address := ""
	if registry.Address != nil {
		address = *registry.Address
	}
	return filterRows(rows, func(row quota.Row) bool {
		if row.Key != quota.KeyOnchainWorkflow {
			return false
		}
		if row.Dimension(quota.DimensionRegistry) == chainName {
			return true
		}
		return address != "" && strings.EqualFold(row.Dimension(quota.DimensionRegistryAddress), address)
	})
}

func ownerRows(rows []quota.Row, owner string) []quota.Row {
	return filterRows(rows, func(row quota.Row) bool {
		if row.Subject.Type != quota.SubjectWorkflowOwner {
			return false
		}
		return owner == "" || strings.EqualFold(row.Subject.ID, owner)
	})
}

func filterRows(rows []quota.Row, keep func(quota.Row) bool) []quota.Row {
	filtered := make([]quota.Row, 0, len(rows))
	for _, row := range rows {
		if keep(row) {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func findRegistry(registries []*tenantctx.Registry, id string) *tenantctx.Registry {
	for _, r := range registries {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func registryIDs(registries []*tenantctx.Registry) []string {
	ids := make([]string, 0, len(registries))
	for _, r := range registries {
		ids = append(ids, r.ID)
	}
	return ids
}
