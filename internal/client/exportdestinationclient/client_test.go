package exportdestinationclient_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/smartcontractkit/cre-cli/internal/client/exportdestinationclient"
	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/environments"
)

const canaryKey = "0123456789abcdef0123456789abcdef"

func newClient(t *testing.T, url string, logBuf io.Writer) *exportdestinationclient.Client {
	t.Helper()
	l := zerolog.New(logBuf).Level(zerolog.DebugLevel)
	creds := &credentials.Credentials{AuthType: credentials.AuthTypeApiKey, APIKey: "test-key"}
	gql := graphqlclient.New(creds, &environments.EnvironmentSet{GraphQLURL: url}, &l)
	return exportdestinationclient.New(gql, &l)
}

func respond(w http.ResponseWriter, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func TestGet(t *testing.T) {
	t.Parallel()

	t.Run("returns the destination", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"data": map[string]any{"datadogDestination": map[string]any{
				"site": "us1", "enabled": true, "apiKeyUpdatedAt": "2026-12-01T10:00:00Z",
			}}})
		}))
		t.Cleanup(srv.Close)

		d, err := newClient(t, srv.URL, io.Discard).Get(context.Background())
		require.NoError(t, err)
		require.NotNil(t, d)
		assert.Equal(t, "us1", d.Site)
		assert.True(t, d.Enabled)
		require.NotNil(t, d.APIKeyUpdatedAt)
	})

	t.Run("returns nil when none is configured", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"data": map[string]any{"datadogDestination": nil}})
		}))
		t.Cleanup(srv.Close)

		d, err := newClient(t, srv.URL, io.Discard).Get(context.Background())
		require.NoError(t, err)
		assert.Nil(t, d)
	})

	t.Run("maps a permission error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"errors": []any{map[string]any{"message": "permission denied"}}})
		}))
		t.Cleanup(srv.Close)

		_, err := newClient(t, srv.URL, io.Discard).Get(context.Background())
		require.ErrorIs(t, err, exportdestinationclient.ErrForbidden)
	})
}

func TestErrorClassification(t *testing.T) {
	t.Parallel()

	serve := func(t *testing.T, h http.HandlerFunc) *exportdestinationclient.Client {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return newClient(t, srv.URL, io.Discard)
	}

	t.Run("a plain HTTP 404 is not 'no destination'", func(t *testing.T) {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
		_, err := c.SetEnabled(context.Background(), true)
		require.Error(t, err)
		assert.NotErrorIs(t, err, exportdestinationclient.ErrNotFound)
	})

	t.Run("NOT_FOUND on Get is left as a plain error", func(t *testing.T) {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"errors": []any{map[string]any{"message": "destination not found", "extensions": map[string]any{"code": "NOT_FOUND"}}}})
		})
		_, err := c.Get(context.Background())
		require.Error(t, err)
		assert.NotErrorIs(t, err, exportdestinationclient.ErrNotFound)
	})

	t.Run("the platform's permission wording is forbidden, not unauthenticated", func(t *testing.T) {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"errors": []any{map[string]any{
				"message":    "unauthorized: user does not have cre:export_destination:read permission",
				"extensions": map[string]any{"code": "UNAUTHORIZED"},
			}}})
		})
		_, err := c.Get(context.Background())
		require.ErrorIs(t, err, exportdestinationclient.ErrForbidden)
		assert.NotErrorIs(t, err, exportdestinationclient.ErrUnauthenticated)
	})

	t.Run("no auth is unauthenticated", func(t *testing.T) {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"errors": []any{map[string]any{"message": "unauthorized: no auth found"}}})
		})
		_, err := c.Get(context.Background())
		require.ErrorIs(t, err, exportdestinationclient.ErrUnauthenticated)
	})

	t.Run("HTTP 401 is unauthenticated and 403 is forbidden", func(t *testing.T) {
		for code, want := range map[int]error{401: exportdestinationclient.ErrUnauthenticated, 403: exportdestinationclient.ErrForbidden} {
			c := serve(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) })
			_, err := c.Get(context.Background())
			require.ErrorIs(t, err, want, "status %d", code)
		}
	})

	t.Run("an expired session is reported as unauthenticated", func(t *testing.T) {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"errors": []any{map[string]any{"message": "unauthenticated: token expired"}}})
		})
		_, err := c.Get(context.Background())
		require.ErrorIs(t, err, exportdestinationclient.ErrUnauthenticated)
	})
}

func TestUpsert_SendsKeyAsVariableAndNeverLogsIt(t *testing.T) {
	t.Parallel()

	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		respond(w, map[string]any{"data": map[string]any{"upsertDatadogDestination": map[string]any{"site": "us1", "enabled": true}}})
	}))
	t.Cleanup(srv.Close)

	key, err := exportdestinationclient.NewAPIKey(canaryKey)
	require.NoError(t, err)
	enabled := true
	var logs bytes.Buffer

	d, err := newClient(t, srv.URL, &logs).Upsert(context.Background(), exportdestinationclient.UpsertInput{
		Site: "us1", APIKey: &key, Enabled: &enabled,
	})
	require.NoError(t, err)
	assert.Equal(t, "us1", d.Site)

	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	require.NoError(t, json.Unmarshal(body, &req))
	assert.NotContains(t, req.Query, canaryKey, "the key must travel as a variable, not in the query text")
	assert.Equal(t, map[string]any{"site": "us1", "apiKey": canaryKey, "enabled": true}, req.Variables["input"])

	assert.NotContains(t, logs.String(), canaryKey, "debug logs must not contain the API key")
}

func TestUpsert_ErrorsNeverContainKey(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]any{"errors": []any{map[string]any{"message": "site mismatch"}}})
	}))
	t.Cleanup(srv.Close)

	key, err := exportdestinationclient.NewAPIKey(canaryKey)
	require.NoError(t, err)
	var logs bytes.Buffer
	_, err = newClient(t, srv.URL, &logs).Upsert(context.Background(), exportdestinationclient.UpsertInput{Site: "us1", APIKey: &key})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), canaryKey)
	assert.NotContains(t, logs.String(), canaryKey)
}

func TestSetEnabled(t *testing.T) {
	t.Parallel()

	t.Run("sends the flag", func(t *testing.T) {
		var body []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ = io.ReadAll(r.Body)
			respond(w, map[string]any{"data": map[string]any{"setDatadogDestinationEnabled": map[string]any{"site": "us1", "enabled": false}}})
		}))
		t.Cleanup(srv.Close)

		d, err := newClient(t, srv.URL, io.Discard).SetEnabled(context.Background(), false)
		require.NoError(t, err)
		assert.False(t, d.Enabled)
		assert.Contains(t, string(body), `"enabled":false`)
	})

	t.Run("maps NOT_FOUND", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"errors": []any{map[string]any{"message": "destination not found", "extensions": map[string]any{"code": "NOT_FOUND"}}}})
		}))
		t.Cleanup(srv.Close)

		_, err := newClient(t, srv.URL, io.Discard).SetEnabled(context.Background(), true)
		require.ErrorIs(t, err, exportdestinationclient.ErrNotFound)
	})
}

func TestAPIKey_NeverFormatsTheValue(t *testing.T) {
	t.Parallel()

	key, err := exportdestinationclient.NewAPIKey(canaryKey)
	require.NoError(t, err)

	j, err := json.Marshal(map[string]any{"key": key, "ptr": &key})
	require.NoError(t, err)
	for _, s := range []string{
		fmt.Sprint(key), fmt.Sprintf("%v", key), fmt.Sprintf("%+v", key), fmt.Sprintf("%#v", key),
		fmt.Sprintf("%s", key), fmt.Sprintf("%q", key), fmt.Sprintf("%v", &key), string(j),
		fmt.Sprintf("%v", exportdestinationclient.UpsertInput{Site: "us1", APIKey: &key}),
	} {
		assert.NotContains(t, s, canaryKey)
	}
	assert.Equal(t, canaryKey, key.Reveal())
}

func TestNewAPIKey_Validation(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"", "   ", "short", canaryKey + "0", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"} {
		_, err := exportdestinationclient.NewAPIKey(bad)
		require.Error(t, err)
		if bad != "" && bad != "   " {
			assert.NotContains(t, err.Error(), bad, "validation errors must not echo the input")
		}
	}
	_, err := exportdestinationclient.NewAPIKey("  " + canaryKey + "\n")
	require.NoError(t, err, "surrounding whitespace is trimmed")
}

func TestNormalizeSite(t *testing.T) {
	t.Parallel()

	got, err := exportdestinationclient.NormalizeSite(" US1-FED ")
	require.NoError(t, err)
	assert.Equal(t, "us1-fed", got)

	_, err = exportdestinationclient.NormalizeSite("https://evil.example")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "supported sites")
}
