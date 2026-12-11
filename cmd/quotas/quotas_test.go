package quotas_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/machinebox/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/cmd/quotas"
	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
	"github.com/smartcontractkit/cre-cli/internal/client/registryquotaclient"
	"github.com/smartcontractkit/cre-cli/internal/quota"
	"github.com/smartcontractkit/cre-cli/internal/tenantctx"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

const (
	registryAddress = "0x4Ac54353FA4Fa961AfcC5ec4B118596d3305E7e5"
	chainSelector   = "5009297550715157269"
	ownerAddress    = "0x1111111111111111111111111111111111111111"
)

type fakeExecutor struct {
	data  string
	errs  []error
	err   error
	calls int
}

func (f *fakeExecutor) Execute(_ context.Context, _ *graphql.Request, resp any) error {
	f.calls++
	if f.data != "" {
		if err := json.Unmarshal([]byte(f.data), resp); err != nil {
			return err
		}
	}
	return f.err
}

func (f *fakeExecutor) ExecuteAll(_ context.Context, _ string, _ map[string]any, resp any) ([]error, error) {
	f.calls++
	if f.data != "" {
		if err := json.Unmarshal([]byte(f.data), resp); err != nil {
			return nil, err
		}
	}
	if len(f.errs) > 0 {
		return f.errs, nil
	}
	if f.err != nil {
		return []error{f.err}, nil
	}
	return nil, nil
}

func strPtr(s string) *string { return &s }

func tenantContext() *tenantctx.EnvironmentContext {
	return &tenantctx.EnvironmentContext{Registries: []*tenantctx.Registry{
		{
			ID:            "onchain:ethereum-mainnet",
			Label:         "ethereum-mainnet (0x4Ac5...7e5)",
			Type:          "on-chain",
			ChainSelector: strPtr(chainSelector),
			// Lower case on purpose: matching must ignore address case.
			Address: strPtr(strings.ToLower(registryAddress)),
		},
		{ID: "private", Label: "Private (Chainlink-hosted)", Type: "off-chain"},
	}}
}

const fullData = `{"getRegistryQuotas": {
  "registryLimits": [
    {"quotaKey": "PerOrg.PrivateRegistry.WorkflowLimit", "service": "cre",
      "dimensions": [{"key": "registry", "value": "private"}, {"key": "donFamily", "value": "zone-b"}],
      "currentValue": "4", "totalLimit": "0"},
    {"quotaKey": "PerOrg.PrivateRegistry.WorkflowLimit", "service": "cre",
      "dimensions": [{"key": "registry", "value": "private"}, {"key": "donFamily", "value": "zone-a"}],
      "currentValue": "4", "totalLimit": "5"},
    {"quotaKey": "PerOwner.OnchainRegistry.WorkflowLimit", "service": "cre",
      "dimensions": [
        {"key": "registry", "value": "ethereum-mainnet"},
        {"key": "registryAddress", "value": "0x4Ac54353FA4Fa961AfcC5ec4B118596d3305E7e5"},
        {"key": "owner", "value": "0x1111111111111111111111111111111111111111"},
        {"key": "donFamily", "value": "zone-a"}],
      "currentValue": "4", "totalLimit": "3"}
  ],
  "ownerLimits": [
    {"quotaKey": "PerOrg.OnchainRegistry.LinkedKeyLimit", "service": "cre",
      "dimensions": [], "currentValue": "3", "totalLimit": "3"}
  ]
}}`

func run(t *testing.T, exec *fakeExecutor, view quotas.View, opts quotas.Options, format string) (stdout, stderr string, err error) {
	t.Helper()
	return runWith(t, exec, tenantContext(), view, opts, format)
}

func runWith(t *testing.T, exec *fakeExecutor, ctx *tenantctx.EnvironmentContext, view quotas.View, opts quotas.Options, format string) (stdout, stderr string, err error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, _ := os.Pipe()
	errR, errW, _ := os.Pipe()
	os.Stdout, os.Stderr = outW, errW

	err = quotas.NewHandler(exec, ctx, "org-1").Execute(context.Background(), view, opts, format)

	outW.Close()
	errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	outBytes, _ := io.ReadAll(outR)
	errBytes, _ := io.ReadAll(errR)
	return string(outBytes), string(errBytes), err
}

func TestQuotas_Summary(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewSummary, quotas.Options{}, "")
	require.NoError(t, err)

	for _, want := range []string{
		"Service quotas for your organization",
		"Linked keys",
		"3 / 3 used, at limit",
		"Private registry",
		"zone-a workflows  4 / 5, 1 remaining",
		"zone-b workflows  disabled (4 active)",
		"On-chain registry ethereum-mainnet",
		"0x1111...1111",
		"4 / 3, over limit",
	} {
		assert.Contains(t, stdout, want)
	}
	assert.Less(t, strings.Index(stdout, "zone-a"), strings.Index(stdout, "zone-b"), "DON families are sorted")
	assert.NotContains(t, stdout, "user context")
	assert.Contains(t, stdout, "To request a higher limit")
	assert.Contains(t, stdout, quota.ServiceQuotasURL)
}

func TestQuotas_Org(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewOrg, quotas.Options{}, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, "Organization quotas")
	assert.Contains(t, stdout, "Linked keys")
	assert.Contains(t, stdout, "3 / 3 used, at limit")
	assert.NotContains(t, stdout, "Members")
}

func TestQuotas_Registry(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewRegistry, quotas.Options{}, "")
	require.NoError(t, err)

	for _, want := range []string{
		"Registry quotas",
		"Private (Chainlink-hosted)",
		"ID:   private",
		"Type: off-chain",
		"Workflows by DON family:",
		"ethereum-mainnet (0x4Ac5...7e5)",
		"ID:   onchain:ethereum-mainnet",
		"Type: on-chain",
		"Workflows by owner and DON family:",
		"4 / 3 active (over limit)",
	} {
		assert.Contains(t, stdout, want)
	}
}

func TestQuotas_RegistryFilter(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewRegistry, quotas.Options{RegistryID: "private"}, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, "Private (Chainlink-hosted)")
	assert.NotContains(t, stdout, "ethereum-mainnet")
}

func TestQuotas_UnknownRegistry(t *testing.T) {
	exec := &fakeExecutor{data: fullData}
	_, _, err := run(t, exec, quotas.ViewRegistry, quotas.Options{RegistryID: "nope"}, "")
	require.ErrorContains(t, err, `unknown registry "nope"; valid IDs: onchain:ethereum-mainnet, private`)
	assert.Equal(t, 0, exec.calls, "the API is not called for an unknown registry")
}

func TestQuotas_Owners(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewOwners, quotas.Options{}, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, "Workflow owner quotas")
	assert.Contains(t, stdout, ownerAddress+" (ethereum-mainnet)")
	assert.Contains(t, stdout, "4 / 3 active (over limit)")
}

func TestQuotas_OwnersFilter(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewOwners, quotas.Options{Owner: strings.ToUpper(ownerAddress)}, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, ownerAddress)
	assert.NotContains(t, stdout, "No quotas found")
}

func TestQuotas_OwnersFilterMiss(t *testing.T) {
	_, stderr, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewOwners, quotas.Options{Owner: "0x2222222222222222222222222222222222222222"}, "")
	require.NoError(t, err)

	assert.Contains(t, stderr, `No quotas found for workflow owner "0x2222222222222222222222222222222222222222"`)
}

func TestQuotas_JSON(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewSummary, quotas.Options{}, workflowresolve.OutputFormatJSON)
	require.NoError(t, err)

	var report struct {
		OrganizationID string `json:"organizationId"`
		GeneratedAt    string `json:"generatedAt"`
		Quotas         []struct {
			Key     string `json:"key"`
			Subject struct {
				Type       string `json:"type"`
				ID         string `json:"id"`
				RegistryID string `json:"registryId"`
			} `json:"subject"`
			Dimensions []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"dimensions"`
			Limit struct {
				Effective       int    `json:"effective"`
				PlatformDefault *int   `json:"platformDefault"`
				Source          string `json:"source"`
			} `json:"limit"`
			Usage *struct {
				Current     int      `json:"current"`
				Utilization *float64 `json:"utilization"`
				Method      string   `json:"method"`
			} `json:"usage"`
			State string `json:"state"`
		} `json:"quotas"`
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &report), stdout)

	assert.Equal(t, "org-1", report.OrganizationID)
	assert.NotEmpty(t, report.GeneratedAt)
	assert.Empty(t, report.Warnings)
	require.Len(t, report.Quotas, 4)

	linked := report.Quotas[0]
	assert.Equal(t, string(quota.KeyLinkedOwners), linked.Key)
	assert.Equal(t, "ORGANIZATION", linked.Subject.Type)
	assert.Equal(t, "org-1", linked.Subject.ID)
	assert.Equal(t, 3, linked.Limit.Effective)
	assert.Equal(t, "AT_LIMIT", linked.State)
	require.NotNil(t, linked.Usage)
	assert.Equal(t, 3, linked.Usage.Current)
	assert.Equal(t, "EXACT_COUNT", linked.Usage.Method)

	onchain := report.Quotas[3]
	assert.Equal(t, string(quota.KeyOnchainWorkflow), onchain.Key)
	assert.Equal(t, "WORKFLOW_OWNER", onchain.Subject.Type)
	assert.Equal(t, ownerAddress, onchain.Subject.ID)
	assert.Equal(t, "ethereum-mainnet", onchain.Subject.RegistryID)
	assert.Len(t, onchain.Dimensions, 4)
	assert.Equal(t, "OVER_LIMIT", onchain.State)

	for _, row := range report.Quotas {
		assert.Nil(t, row.Limit.PlatformDefault, "platformDefault is unknown and must be omitted")
		assert.Empty(t, row.Limit.Source, "source is unknown and must be omitted")
	}
	assert.NotContains(t, stdout, `"platformDefault"`)
	assert.NotContains(t, stdout, `"source"`)
	assert.NotContains(t, stdout, "To request a higher limit", "guidance is text-only")
}

func TestQuotas_PartialResult(t *testing.T) {
	data := `{"getRegistryQuotas": {
	  "registryLimits": [
	    {"quotaKey": "PerOrg.PrivateRegistry.WorkflowLimit",
	      "dimensions": [{"key": "registry", "value": "private"}, {"key": "donFamily", "value": "zone-a"}],
	      "currentValue": "1", "totalLimit": "3"}
	  ],
	  "ownerLimits": []
	}}`
	exec := &fakeExecutor{
		data: data,
		errs: []error{
			errors.New("cre api error: quota PerOwner.OnchainRegistry.WorkflowLimit is not available"),
			errors.New("cre api error: quota PerOrg.OnchainRegistry.LinkedKeyLimit is not available"),
		},
	}

	t.Run("text", func(t *testing.T) {
		stdout, stderr, err := run(t, exec, quotas.ViewSummary, quotas.Options{}, "")
		require.NoError(t, err, "a partial result is not a failure")
		assert.Contains(t, stdout, "zone-a workflows  1 / 3, 2 remaining")
		assert.Contains(t, stderr, "Linked-owner quota unavailable")
		assert.Contains(t, stderr, "On-chain workflow quota unavailable")
		assert.Contains(t, stderr, "PerOwner.OnchainRegistry.WorkflowLimit is not available")
	})

	t.Run("json keeps unreadable quotas out", func(t *testing.T) {
		stdout, _, err := run(t, exec, quotas.ViewSummary, quotas.Options{}, workflowresolve.OutputFormatJSON)
		require.NoError(t, err)

		var report struct {
			Quotas []struct {
				Key string `json:"key"`
			} `json:"quotas"`
			Warnings []string `json:"warnings"`
		}
		require.NoError(t, json.Unmarshal([]byte(stdout), &report))
		require.Len(t, report.Quotas, 1)
		assert.Equal(t, string(quota.KeyPrivateWorkflow), report.Quotas[0].Key)
		assert.Contains(t, report.Warnings[0], "PerOwner.OnchainRegistry.WorkflowLimit")
		assert.Contains(t, report.Warnings[0], "PerOrg.OnchainRegistry.LinkedKeyLimit")
	})
}

func TestQuotas_JSONRegistryFilter(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewRegistry, quotas.Options{RegistryID: "private"}, workflowresolve.OutputFormatJSON)
	require.NoError(t, err)

	var report struct {
		Quotas []struct {
			Key string `json:"key"`
		} `json:"quotas"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &report))
	require.Len(t, report.Quotas, 2)
	for _, row := range report.Quotas {
		assert.Equal(t, string(quota.KeyPrivateWorkflow), row.Key)
	}

	stdout, _, err = run(t, &fakeExecutor{data: fullData}, quotas.ViewRegistry, quotas.Options{RegistryID: "onchain:ethereum-mainnet"}, workflowresolve.OutputFormatJSON)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(stdout), &report))
	require.Len(t, report.Quotas, 1)
	assert.Equal(t, string(quota.KeyOnchainWorkflow), report.Quotas[0].Key)
}

func TestQuotas_JSONOwnerFilter(t *testing.T) {
	stdout, _, err := run(t, &fakeExecutor{data: fullData}, quotas.ViewOwners, quotas.Options{Owner: ownerAddress}, workflowresolve.OutputFormatJSON)
	require.NoError(t, err)

	var report struct {
		Quotas []struct {
			Key     string `json:"key"`
			Subject struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"subject"`
		} `json:"quotas"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &report))
	require.Len(t, report.Quotas, 1)
	assert.Equal(t, string(quota.KeyOnchainWorkflow), report.Quotas[0].Key)
	assert.Equal(t, "WORKFLOW_OWNER", report.Quotas[0].Subject.Type)
	assert.Equal(t, ownerAddress, report.Quotas[0].Subject.ID)
}

func TestQuotas_StaleContext(t *testing.T) {
	ctx := &tenantctx.EnvironmentContext{Registries: []*tenantctx.Registry{{
		ID:            "onchain:ethereum-mainnet",
		Label:         "ethereum-mainnet (0x4Ac5...7e5)",
		Type:          "on-chain",
		ChainSelector: strPtr(chainSelector),
		Address:       strPtr(registryAddress),
	}}}
	data := `{"getRegistryQuotas": {
	  "registryLimits": [
	    {"quotaKey": "PerOwner.OnchainRegistry.WorkflowLimit",
	      "dimensions": [
	        {"key": "registry", "value": "ethereum-testnet-sepolia"},
	        {"key": "registryAddress", "value": "0x3333333333333333333333333333333333333333"},
	        {"key": "owner", "value": "0x1111111111111111111111111111111111111111"},
	        {"key": "donFamily", "value": "zone-a"}],
	      "currentValue": "0", "totalLimit": "1"}
	  ],
	  "ownerLimits": []
	}}`
	stdout, stderr, err := runWith(t, &fakeExecutor{data: data}, ctx, quotas.ViewSummary, quotas.Options{}, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, "ethereum-testnet-sepolia (0x3333...3333)")
	assert.Contains(t, stdout, "Run `cre login` to refresh it")
	assert.NotContains(t, stdout, "Private (Chainlink-hosted)")
	assert.NotContains(t, stderr, "Linked-owner quota unavailable", "the linked-owner quota is absent, not unreadable")
}

func TestQuotas_OwnersUnavailableWithFilter(t *testing.T) {
	data := `{"getRegistryQuotas": {"registryLimits": [], "ownerLimits": []}}`
	exec := &fakeExecutor{
		data: data,
		errs: []error{errors.New("cre api error: quota PerOwner.OnchainRegistry.WorkflowLimit is not available")},
	}

	_, stderr, err := run(t, exec, quotas.ViewOwners, quotas.Options{Owner: ownerAddress}, "")
	require.NoError(t, err)

	assert.Contains(t, stderr, "On-chain workflow quota unavailable")
	assert.NotContains(t, stderr, "No quotas found for workflow owner")
}

func TestQuotas_Empty(t *testing.T) {
	stdout, stderr, err := runWith(t, &fakeExecutor{data: `{"getRegistryQuotas": {"registryLimits": [], "ownerLimits": []}}`}, &tenantctx.EnvironmentContext{}, quotas.ViewSummary, quotas.Options{}, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, "Service quotas for your organization")
	assert.Contains(t, stderr, "No quotas found for this environment")
}

func TestQuotas_UnavailableIsNotReportedAsEmpty(t *testing.T) {
	exec := &fakeExecutor{
		data: `{"getRegistryQuotas": {"registryLimits": [], "ownerLimits": []}}`,
		errs: []error{errors.New("cre api error: quota PerOrg.OnchainRegistry.LinkedKeyLimit is not available")},
	}
	_, stderr, err := runWith(t, exec, &tenantctx.EnvironmentContext{}, quotas.ViewSummary, quotas.Options{}, "")
	require.NoError(t, err)

	assert.Contains(t, stderr, "Linked-owner quota unavailable")
	assert.NotContains(t, stderr, "No quotas found for this environment")
}

func TestQuotas_InvalidLimitWarnsAndKeepsOtherRows(t *testing.T) {
	data := `{"getRegistryQuotas": {
	  "registryLimits": [
	    {"quotaKey": "PerOrg.PrivateRegistry.WorkflowLimit",
	      "dimensions": [{"key": "registry", "value": "private"}, {"key": "donFamily", "value": "zone-a"}],
	      "currentValue": "1", "totalLimit": null},
	    {"quotaKey": "PerOrg.PrivateRegistry.WorkflowLimit",
	      "dimensions": [{"key": "registry", "value": "private"}, {"key": "donFamily", "value": "zone-b"}],
	      "currentValue": "2", "totalLimit": "3"}
	  ],
	  "ownerLimits": []
	}}`
	stdout, stderr, err := run(t, &fakeExecutor{data: data}, quotas.ViewSummary, quotas.Options{}, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, "zone-b")
	assert.NotContains(t, stdout, "zone-a")
	assert.Contains(t, stderr, "invalid limit")
}

func TestQuotas_PermissionErrorWithEmptyData(t *testing.T) {
	exec := &fakeExecutor{
		data: `{"getRegistryQuotas": {"registryLimits": [], "ownerLimits": []}}`,
		errs: []error{errors.New("cre api error: quota PerOwner.OnchainRegistry.WorkflowLimit requires the platform:owner_address:read permission")},
	}

	_, _, err := run(t, exec, quotas.ViewSummary, quotas.Options{}, "")
	require.ErrorIs(t, err, registryquotaclient.ErrPermissionDenied)
}

func TestQuotas_UnattributedErrorDoesNotLookEmpty(t *testing.T) {
	exec := &fakeExecutor{
		data: `{"getRegistryQuotas": {"registryLimits": [], "ownerLimits": []}}`,
		errs: []error{errors.New("cre api error: backend unavailable")},
	}
	stdout, stderr, err := runWith(t, exec, &tenantctx.EnvironmentContext{}, quotas.ViewSummary, quotas.Options{}, "")
	require.NoError(t, err)

	assert.Contains(t, stderr, "backend unavailable")
	assert.NotContains(t, stdout, "No quotas found")
	assert.NotContains(t, stderr, "No quotas found")
}

func TestQuotas_ExpiredTokenIsAuthError(t *testing.T) {
	exec := &fakeExecutor{
		data: `{"getRegistryQuotas": {"registryLimits": [], "ownerLimits": []}}`,
		errs: []error{&graphqlclient.HTTPStatusError{StatusCode: 401, Message: "invalid api key"}},
	}

	_, _, err := run(t, exec, quotas.ViewSummary, quotas.Options{}, "")
	require.Error(t, err)
	assert.True(t, graphqlclient.IsAuthError(err))
	assert.NotErrorIs(t, err, registryquotaclient.ErrPermissionDenied, "an expired token is not a missing quota permission")
}

func TestQuotas_FetchErrors(t *testing.T) {
	t.Run("permission denied", func(t *testing.T) {
		_, _, err := run(t, &fakeExecutor{err: errors.New("cre api error: unauthorized: user does not have sufficient permissions. Requires one of: [platform:limits:read/cre platform:owner_address:read])")}, quotas.ViewSummary, quotas.Options{}, "")
		require.ErrorIs(t, err, registryquotaclient.ErrPermissionDenied)
	})
}
