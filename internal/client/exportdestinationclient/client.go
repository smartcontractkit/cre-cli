// Package exportdestinationclient is the only place that knows the GraphQL
// operations for the export destination.
package exportdestinationclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
)

// Sites are the Datadog sites the exporter supports.
var Sites = []string{"us1", "us3", "us5", "eu1", "uk1", "ap1", "ap2", "us1-fed", "us2-fed"}

func NormalizeSite(s string) (string, error) {
	site := strings.ToLower(strings.TrimSpace(s))
	for _, v := range Sites {
		if site == v {
			return site, nil
		}
	}
	return "", fmt.Errorf("unsupported Datadog site %q; supported sites: %s", s, strings.Join(Sites, ", "))
}

type Destination struct {
	Site            string     `json:"site"`
	Enabled         bool       `json:"enabled"`
	APIKeyUpdatedAt *time.Time `json:"apiKeyUpdatedAt,omitempty"`
	CreatedAt       *time.Time `json:"createdAt,omitempty"`
	UpdatedAt       *time.Time `json:"updatedAt,omitempty"`
}

type UpsertInput struct {
	Site    string
	APIKey  *APIKey
	Enabled *bool
}

var (
	ErrNotFound        = errors.New("no Datadog destination is configured")
	ErrForbidden       = errors.New("not permitted to manage export destinations")
	ErrUnauthenticated = errors.New("not signed in or session expired")
)

var apiKeyPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

// APIKey redacts itself when formatted or serialized. Reveal returns the value.
type APIKey struct{ value string }

func NewAPIKey(raw string) (APIKey, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return APIKey{}, errors.New("the Datadog API key is empty")
	}
	if !apiKeyPattern.MatchString(v) {
		return APIKey{}, errors.New("the Datadog API key must be 32 hexadecimal characters")
	}
	return APIKey{value: v}, nil
}

const redacted = "[REDACTED]"

func (APIKey) String() string               { return redacted }
func (APIKey) GoString() string             { return redacted }
func (APIKey) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (APIKey) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
func (APIKey) Format(f fmt.State, _ rune)   { _, _ = f.Write([]byte(redacted)) }
func (k APIKey) Reveal() string             { return k.value }
func (k APIKey) IsZero() bool               { return k.value == "" }

// wireKey keeps the key redacted in %v/%+v output until JSON encoding.
type wireKey struct{ value string }

func (wireKey) String() string                 { return redacted }
func (wireKey) GoString() string               { return redacted }
func (wireKey) Format(f fmt.State, _ rune)     { _, _ = f.Write([]byte(redacted)) }
func (k wireKey) MarshalJSON() ([]byte, error) { return json.Marshal(k.value) }

type Client struct {
	graphql *graphqlclient.Client
	log     *zerolog.Logger
	timeout time.Duration
}

func New(gql *graphqlclient.Client, log *zerolog.Logger) *Client {
	return &Client{graphql: gql, log: log, timeout: time.Minute}
}

const destinationFields = `
    site
    enabled
    apiKeyUpdatedAt
    createdAt
    updatedAt
`

const getQuery = `
query GetDatadogDestination {
  datadogDestination {` + destinationFields + `}
}
`

const upsertMutation = `
mutation UpsertDatadogDestination($input: UpsertDatadogDestinationInput!) {
  upsertDatadogDestination(input: $input) {` + destinationFields + `}
}
`

const setEnabledMutation = `
mutation SetDatadogDestinationEnabled($input: SetDatadogDestinationEnabledInput!) {
  setDatadogDestinationEnabled(input: $input) {` + destinationFields + `}
}
`

// do runs one operation and returns the first GraphQL error, or the transport/HTTP error.
func (c *Client) do(ctx context.Context, query string, vars map[string]any, out any) error {
	errs, err := c.graphql.ExecuteAll(ctx, query, vars, out)
	if err != nil {
		return err
	}
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// Get returns nil when no destination is configured.
func (c *Client) Get(parent context.Context) (*Destination, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()

	var env struct {
		DatadogDestination *Destination `json:"datadogDestination"`
	}
	if err := c.do(ctx, getQuery, nil, &env); err != nil {
		return nil, classify("get Datadog destination", err, false)
	}
	return env.DatadogDestination, nil
}

func (c *Client) Upsert(parent context.Context, in UpsertInput) (*Destination, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()

	input := map[string]any{"site": in.Site}
	if in.APIKey != nil && !in.APIKey.IsZero() {
		input["apiKey"] = wireKey{in.APIKey.Reveal()}
	}
	if in.Enabled != nil {
		input["enabled"] = *in.Enabled
	}

	var env struct {
		UpsertDatadogDestination *Destination `json:"upsertDatadogDestination"`
	}
	if err := c.do(ctx, upsertMutation, map[string]any{"input": input}, &env); err != nil {
		err = classify("save Datadog destination", err, false)
		if in.APIKey != nil && !in.APIKey.IsZero() && strings.Contains(err.Error(), in.APIKey.Reveal()) {
			return nil, errors.New(strings.ReplaceAll(err.Error(), in.APIKey.Reveal(), redacted))
		}
		return nil, err
	}
	if env.UpsertDatadogDestination == nil {
		return nil, errors.New("save Datadog destination: empty response from the platform")
	}
	return env.UpsertDatadogDestination, nil
}

func (c *Client) SetEnabled(parent context.Context, enabled bool) (*Destination, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()

	var env struct {
		SetDatadogDestinationEnabled *Destination `json:"setDatadogDestinationEnabled"`
	}
	vars := map[string]any{"input": map[string]any{"enabled": enabled}}
	if err := c.do(ctx, setEnabledMutation, vars, &env); err != nil {
		return nil, classify("update Datadog destination", err, true)
	}
	if env.SetDatadogDestinationEnabled == nil {
		return nil, errors.New("update Datadog destination: empty response from the platform")
	}
	return env.SetDatadogDestinationEnabled, nil
}

// classify maps platform failures to sentinel errors. HTTP status and token
// failures come from graphqlclient; GraphQL errors carry extensions.code
// (NOT_FOUND) and messages like "unauthorized: user does not have X permission".
func classify(op string, err error, mayBeNotFound bool) error {
	wrap := func(s error) error { return fmt.Errorf("%s: %w", op, s) }

	var statusErr *graphqlclient.HTTPStatusError
	switch {
	case errors.Is(err, graphqlclient.ErrTokenRefresh):
		return wrap(ErrUnauthenticated)
	case errors.As(err, &statusErr):
		switch statusErr.StatusCode {
		case http.StatusUnauthorized:
			return wrap(ErrUnauthenticated)
		case http.StatusForbidden:
			return wrap(ErrForbidden)
		}
		return wrap(err)
	}

	var gqlErr *graphqlclient.GraphQLError
	if !errors.As(err, &gqlErr) {
		return wrap(err)
	}
	code, _ := gqlErr.Extensions["code"].(string)
	lower := strings.ToLower(gqlErr.Message)
	switch {
	case mayBeNotFound && code == "NOT_FOUND":
		return wrap(ErrNotFound)
	case strings.Contains(lower, "permission") || strings.Contains(lower, "forbidden") ||
		strings.Contains(lower, "disallow") || strings.Contains(lower, "org is restricted"):
		return wrap(ErrForbidden)
	case strings.Contains(lower, "no auth found") || strings.Contains(lower, "missing user") ||
		strings.Contains(lower, "missing org") || strings.Contains(lower, "unauthenticated") ||
		strings.Contains(lower, "token"):
		return wrap(ErrUnauthenticated)
	}
	return wrap(err)
}
