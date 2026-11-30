package quota_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/internal/client/registryquotaclient"
	"github.com/smartcontractkit/cre-cli/internal/quota"
	"github.com/smartcontractkit/cre-cli/internal/tenantctx"
)

const (
	registryAddress = "0x4Ac54353FA4Fa961AfcC5ec4B118596d3305E7e5"
	ownerAddress    = "0x1111111111111111111111111111111111111111"
)

func amount(t *testing.T, value string) *registryquotaclient.Amount {
	t.Helper()
	var a registryquotaclient.Amount
	require.NoError(t, json.Unmarshal([]byte(`"`+value+`"`), &a))
	return &a
}

func dims(values ...string) []registryquotaclient.QuotaDimension {
	dimensions := make([]registryquotaclient.QuotaDimension, 0, len(values)/2)
	for i := 0; i+1 < len(values); i += 2 {
		dimensions = append(dimensions, registryquotaclient.QuotaDimension{Key: values[i], Value: values[i+1]})
	}
	return dimensions
}

func usageLimit(t *testing.T, key, current, limit string, dimensions []registryquotaclient.QuotaDimension) registryquotaclient.ServiceUsageLimit {
	t.Helper()
	return registryquotaclient.ServiceUsageLimit{
		QuotaKey:     key,
		Dimensions:   dimensions,
		CurrentValue: amount(t, current),
		TotalLimit:   *amount(t, limit),
	}
}

func registries() []*tenantctx.Registry {
	return []*tenantctx.Registry{
		{
			ID:            "onchain:ethereum-mainnet",
			Label:         "ethereum-mainnet (0x4Ac5...7e5)",
			Type:          "on-chain",
			ChainSelector: ptr("5009297550715157269"),
			Address:       ptr(registryAddress),
		},
		{ID: "private", Label: "Private (Chainlink-hosted)", Type: "off-chain"},
	}
}

func ptr(s string) *string { return &s }

func TestBuild_ReadableQuotas(t *testing.T) {
	limits := &registryquotaclient.Quotas{
		RegistryLimits: []registryquotaclient.ServiceUsageLimit{
			usageLimit(t, string(quota.KeyPrivateWorkflow), "4", "10", dims(
				quota.DimensionRegistry, "private",
				quota.DimensionDonFamily, "zone-a",
			)),
			usageLimit(t, string(quota.KeyPrivateWorkflow), "4", "0", dims(
				quota.DimensionRegistry, "private",
				quota.DimensionDonFamily, "zone-b",
			)),
			usageLimit(t, string(quota.KeyOnchainWorkflow), "3", "3", dims(
				quota.DimensionRegistry, "ethereum-mainnet",
				quota.DimensionRegistryAddress, registryAddress,
				quota.DimensionOwner, ownerAddress,
				quota.DimensionDonFamily, "zone-a",
			)),
		},
		OwnerLimits: []registryquotaclient.ServiceUsageLimit{
			usageLimit(t, string(quota.KeyLinkedOwners), "1", "1", dims()),
		},
	}

	snapshot := quota.Build("org-1", limits, registries(), nil)

	require.Len(t, snapshot.Rows, 4)
	linked := snapshot.Rows[0]
	assert.Equal(t, quota.KeyLinkedOwners, linked.Key)
	assert.Equal(t, quota.Subject{Type: quota.SubjectOrganization, ID: "org-1"}, linked.Subject)
	assert.Empty(t, linked.Dimensions)
	assert.Equal(t, "1", linked.Limit.Effective.String())
	require.NotNil(t, linked.Usage)
	assert.Equal(t, "1", linked.Usage.Current.String())
	assert.Equal(t, quota.StateAtLimit, linked.State)
	require.NotNil(t, linked.Usage.Utilization)
	assert.Equal(t, 1.0, *linked.Usage.Utilization)

	require.NotNil(t, snapshot.Organization.LinkedKeys)
	assert.Equal(t, quota.StateAtLimit, snapshot.Organization.LinkedKeys.State)

	require.NotNil(t, snapshot.Private)
	require.Len(t, snapshot.Private.Families, 2)
	assert.Equal(t, "zone-a", snapshot.Private.Families[0].Name)
	assert.Equal(t, quota.StateOK, snapshot.Private.Families[0].State)
	assert.Equal(t, "zone-b", snapshot.Private.Families[1].Name)
	assert.Equal(t, quota.StateDisabled, snapshot.Private.Families[1].State)

	require.Len(t, snapshot.Onchain, 1)
	require.Len(t, snapshot.Onchain[0].Owners, 1)
	assert.Equal(t, ownerAddress, snapshot.Onchain[0].Owners[0].Address)
	assert.Equal(t, quota.StateAtLimit, snapshot.Onchain[0].Owners[0].Families[0].State)

	private := snapshot.Rows[1]
	assert.Equal(t, quota.KeyPrivateWorkflow, private.Key)
	assert.Equal(t, []quota.Dimension{
		{Name: quota.DimensionRegistry, Value: "private"},
		{Name: quota.DimensionDonFamily, Value: "zone-a"},
	}, private.Dimensions)
	assert.Equal(t, quota.SubjectOrganization, private.Subject.Type)

	onchain := snapshot.Rows[3]
	assert.Equal(t, quota.KeyOnchainWorkflow, onchain.Key)
	assert.Equal(t, quota.Subject{Type: quota.SubjectWorkflowOwner, ID: ownerAddress, RegistryID: "ethereum-mainnet"}, onchain.Subject)
	assert.Len(t, onchain.Dimensions, 4)
	assert.False(t, snapshot.HasStaleContext())
}

func TestBuild_MissingContext(t *testing.T) {
	limits := &registryquotaclient.Quotas{
		RegistryLimits: []registryquotaclient.ServiceUsageLimit{
			usageLimit(t, string(quota.KeyPrivateWorkflow), "1", "3", dims(
				quota.DimensionRegistry, "private",
				quota.DimensionDonFamily, "zone-a",
			)),
			usageLimit(t, string(quota.KeyOnchainWorkflow), "0", "1", dims(
				quota.DimensionRegistry, "ethereum-testnet-sepolia",
				quota.DimensionRegistryAddress, "0x3333333333333333333333333333333333333333",
				quota.DimensionOwner, ownerAddress,
				quota.DimensionDonFamily, "zone-a",
			)),
		},
	}

	snapshot := quota.Build("org-1", limits, []*tenantctx.Registry{
		{ID: "onchain:ethereum-mainnet", Label: "ethereum-mainnet", Type: "on-chain", Address: ptr(registryAddress)},
	}, nil)

	require.NotNil(t, snapshot.Private)
	assert.False(t, snapshot.Private.InUserContext)
	assert.Equal(t, "Private (Chainlink-hosted)", snapshot.Private.Label)

	require.Len(t, snapshot.Onchain, 2)
	assert.True(t, snapshot.Onchain[0].InUserContext)
	assert.False(t, snapshot.Onchain[1].InUserContext)
	assert.Equal(t, "onchain:ethereum-testnet-sepolia", snapshot.Onchain[1].ID)
	assert.True(t, snapshot.HasStaleContext())
}

func TestBuild_UnreadableQuotas(t *testing.T) {
	failed := map[quota.Key]bool{
		quota.KeyLinkedOwners:    true,
		quota.KeyPrivateWorkflow: true,
		quota.KeyOnchainWorkflow: true,
	}
	snapshot := quota.Build("org-1", &registryquotaclient.Quotas{}, registries(), failed)

	assert.Nil(t, snapshot.Organization.LinkedKeys)
	assert.True(t, snapshot.Organization.LinkedKeysUnavailable)
	require.NotNil(t, snapshot.Private)
	assert.Nil(t, snapshot.Private.Families)
	require.Len(t, snapshot.Onchain, 1)
	assert.Nil(t, snapshot.Onchain[0].Owners)
	assert.Empty(t, snapshot.Rows)
}

func TestBuild_AbsentLinkedKeys(t *testing.T) {
	snapshot := quota.Build("org-1", &registryquotaclient.Quotas{}, registries(), nil)

	assert.Nil(t, snapshot.Organization.LinkedKeys)
	assert.False(t, snapshot.Organization.LinkedKeysUnavailable, "an absent quota is not an unreadable one")
}

func TestBuild_OwnerAddressCaseInsensitive(t *testing.T) {
	limits := &registryquotaclient.Quotas{
		RegistryLimits: []registryquotaclient.ServiceUsageLimit{
			usageLimit(t, string(quota.KeyOnchainWorkflow), "1", "3", dims(
				quota.DimensionRegistry, "ethereum-mainnet",
				quota.DimensionRegistryAddress, registryAddress,
				quota.DimensionOwner, strings.ToLower(ownerAddress),
				quota.DimensionDonFamily, "zone-a",
			)),
			usageLimit(t, string(quota.KeyOnchainWorkflow), "2", "3", dims(
				quota.DimensionRegistry, "ethereum-mainnet",
				quota.DimensionRegistryAddress, registryAddress,
				quota.DimensionOwner, strings.ToUpper(ownerAddress),
				quota.DimensionDonFamily, "zone-b",
			)),
		},
	}

	snapshot := quota.Build("org-1", limits, registries(), nil)

	require.Len(t, snapshot.Onchain, 1)
	require.Len(t, snapshot.Onchain[0].Owners, 1, "the same owner in different casing is one owner")
	assert.Len(t, snapshot.Onchain[0].Owners[0].Families, 2)
}

func TestBuild_InvalidLimitsAreSkipped(t *testing.T) {
	limits := &registryquotaclient.Quotas{
		RegistryLimits: []registryquotaclient.ServiceUsageLimit{
			{
				QuotaKey:     string(quota.KeyPrivateWorkflow),
				Dimensions:   dims(quota.DimensionRegistry, "private", quota.DimensionDonFamily, "zone-a"),
				CurrentValue: amount(t, "1"),
				TotalLimit:   registryquotaclient.Amount{},
			},
			usageLimit(t, string(quota.KeyPrivateWorkflow), "2", "3", dims(
				quota.DimensionRegistry, "private",
				quota.DimensionDonFamily, "zone-b",
			)),
			{
				QuotaKey: string(quota.KeyOnchainWorkflow),
				Dimensions: dims(
					quota.DimensionRegistry, "ethereum-mainnet",
					quota.DimensionRegistryAddress, registryAddress,
					quota.DimensionOwner, ownerAddress,
					quota.DimensionDonFamily, "zone-a",
				),
				CurrentValue: amount(t, "1"),
				TotalLimit:   registryquotaclient.Amount{},
			},
			usageLimit(t, string(quota.KeyOnchainWorkflow), "2", "4", dims(
				quota.DimensionRegistry, "ethereum-mainnet",
				quota.DimensionRegistryAddress, registryAddress,
				quota.DimensionOwner, ownerAddress,
				quota.DimensionDonFamily, "zone-b",
			)),
		},
		OwnerLimits: []registryquotaclient.ServiceUsageLimit{{
			QuotaKey:     string(quota.KeyLinkedOwners),
			Dimensions:   dims(),
			CurrentValue: amount(t, "1"),
			TotalLimit:   registryquotaclient.Amount{},
		}},
	}

	snapshot := quota.Build("org-1", limits, registries(), nil)

	assert.Len(t, snapshot.Warnings, 3, "one warning per skipped row")
	assert.Nil(t, snapshot.Organization.LinkedKeys)
	assert.Len(t, snapshot.Rows, 2, "only the valid private and on-chain rows remain")
	require.NotNil(t, snapshot.Private)
	require.Len(t, snapshot.Private.Families, 1)
	assert.Equal(t, "zone-b", snapshot.Private.Families[0].Name)
	require.Len(t, snapshot.Onchain, 1)
	require.Len(t, snapshot.Onchain[0].Owners, 1)
	require.Len(t, snapshot.Onchain[0].Owners[0].Families, 1)
	assert.Equal(t, "zone-b", snapshot.Onchain[0].Owners[0].Families[0].Name)
}

func TestBuild_InvalidOnlyPrivateIsUnavailable(t *testing.T) {
	limits := &registryquotaclient.Quotas{
		RegistryLimits: []registryquotaclient.ServiceUsageLimit{{
			QuotaKey:     string(quota.KeyPrivateWorkflow),
			Dimensions:   dims(quota.DimensionRegistry, "private", quota.DimensionDonFamily, "zone-a"),
			CurrentValue: amount(t, "1"),
			TotalLimit:   registryquotaclient.Amount{},
		}},
	}

	snapshot := quota.Build("org-1", limits, registries(), nil)

	require.NotNil(t, snapshot.Private)
	assert.Nil(t, snapshot.Private.Families)
	assert.Len(t, snapshot.Warnings, 1)
	assert.Empty(t, snapshot.Rows)
}

func TestStateFor(t *testing.T) {
	tests := []struct {
		name    string
		current string
		limit   string
		want    quota.State
	}{
		{name: "disabled", limit: "0", want: quota.StateDisabled},
		{name: "unknown", limit: "5", want: quota.StateUnknown},
		{name: "ok", current: "3", limit: "5", want: quota.StateOK},
		{name: "near limit at 80 percent", current: "4", limit: "5", want: quota.StateNearLimit},
		{name: "near limit above 80 percent", current: "4.5", limit: "5", want: quota.StateNearLimit},
		{name: "at limit", current: "5", limit: "5", want: quota.StateAtLimit},
		{name: "over limit", current: "6", limit: "5", want: quota.StateOverLimit},
		{name: "invalid current", limit: "5", want: quota.StateUnknown},
		{name: "invalid limit", current: "1", limit: "", want: quota.StateUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var current *registryquotaclient.Amount
			if tt.current != "" {
				current = amount(t, tt.current)
			}
			assert.Equal(t, tt.want, quota.StateFor(current, *amount(t, tt.limit)))
		})
	}
}

func TestStateFor_InvalidCurrentAmount(t *testing.T) {
	current := registryquotaclient.Amount{}
	assert.Equal(t, quota.StateUnknown, quota.StateFor(&current, *amount(t, "5")))
}

func TestBuild_NilLimits(t *testing.T) {
	snapshot := quota.Build("org-1", nil, registries(), nil)
	assert.Empty(t, snapshot.Rows)
	assert.Nil(t, snapshot.Organization.LinkedKeys)
	assert.Nil(t, snapshot.Private)
	assert.Empty(t, snapshot.Onchain)
}
