package graphqlclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/environments"
)

func TestExecuteAll_ReturnsEveryErrorAndData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {"getRegistryQuotas": {"registryLimits": [{"quotaKey": "a"}]}},
			"errors": [
				{"message": "quota a is not available", "path": ["getRegistryQuotas", "registryLimits"], "extensions": {"quotaKey": "a"}},
				{"message": "quota b is not available", "path": ["getRegistryQuotas", "ownerLimits"]}
			]
		}`))
	}))
	t.Cleanup(srv.Close)

	logger := zerolog.Nop()
	client := New(
		&credentials.Credentials{AuthType: credentials.AuthTypeApiKey, APIKey: "k"},
		&environments.EnvironmentSet{GraphQLURL: srv.URL},
		&logger,
	)

	var resp struct {
		GetRegistryQuotas struct {
			RegistryLimits []struct {
				QuotaKey string `json:"quotaKey"`
			} `json:"registryLimits"`
		} `json:"getRegistryQuotas"`
	}
	errs, err := client.ExecuteAll(context.Background(), `query { getRegistryQuotas { registryLimits { quotaKey } } }`, nil, &resp)
	require.NoError(t, err)
	require.Len(t, errs, 2)
	assert.Equal(t, "cre api error: quota a is not available", errs[0].Error())
	assert.Equal(t, "cre api error: quota b is not available", errs[1].Error())

	var first *GraphQLError
	require.ErrorAs(t, errs[0], &first)
	assert.Equal(t, []any{"getRegistryQuotas", "registryLimits"}, first.Path)
	assert.Equal(t, "a", first.Extensions["quotaKey"])

	var second *GraphQLError
	require.ErrorAs(t, errs[1], &second)
	assert.Equal(t, []any{"getRegistryQuotas", "ownerLimits"}, second.Path)
	assert.Nil(t, second.Extensions["quotaKey"])

	require.Len(t, resp.GetRegistryQuotas.RegistryLimits, 1)
	assert.Equal(t, "a", resp.GetRegistryQuotas.RegistryLimits[0].QuotaKey)
}

func TestExecuteAll_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errors": [{"message": "invalid api key"}]}`))
	}))
	t.Cleanup(srv.Close)

	logger := zerolog.Nop()
	client := New(
		&credentials.Credentials{AuthType: credentials.AuthTypeApiKey, APIKey: "k"},
		&environments.EnvironmentSet{GraphQLURL: srv.URL},
		&logger,
	)

	errs, err := client.ExecuteAll(context.Background(), `query { x }`, nil, nil)
	require.Error(t, err)
	assert.Empty(t, errs)
	assert.True(t, IsAuthError(err))
	assert.NotContains(t, err.Error(), srv.URL, "the endpoint URL must not leak into the error")
}
