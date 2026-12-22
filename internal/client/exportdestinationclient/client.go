// Package exportdestinationclient is the only place that knows the GraphQL
// operations for the export destination.
package exportdestinationclient

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/machinebox/graphql"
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

// Get returns nil when no destination is configured.
func (c *Client) Get(parent context.Context) (*Destination, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()

	var env struct {
		DatadogDestination *Destination `json:"datadogDestination"`
	}
	if err := c.graphql.Execute(ctx, graphql.NewRequest(getQuery), &env); err != nil {
		return nil, classify("get Datadog destination", err, false)
	}
	return env.DatadogDestination, nil
}

func (c *Client) Upsert(parent context.Context, in UpsertInput) (*Destination, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()

	input := map[string]any{"site": in.Site}
	if in.APIKey != nil && !in.APIKey.IsZero() {
		input["apiKey"] = in.APIKey.Reveal() // sent as a variable, never in the query text
	}
	if in.Enabled != nil {
		input["enabled"] = *in.Enabled
	}
	req := graphql.NewRequest(upsertMutation)
	req.Var("input", input)

	var env struct {
		UpsertDatadogDestination *Destination `json:"upsertDatadogDestination"`
	}
	if err := c.graphql.Execute(ctx, req, &env); err != nil {
		return nil, classify("save Datadog destination", err, false)
	}
	if env.UpsertDatadogDestination == nil {
		return nil, errors.New("save Datadog destination: empty response from the platform")
	}
	return env.UpsertDatadogDestination, nil
}

func (c *Client) SetEnabled(parent context.Context, enabled bool) (*Destination, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()

	req := graphql.NewRequest(setEnabledMutation)
	req.Var("input", map[string]any{"enabled": enabled})

	var env struct {
		SetDatadogDestinationEnabled *Destination `json:"setDatadogDestinationEnabled"`
	}
	if err := c.graphql.Execute(ctx, req, &env); err != nil {
		return nil, classify("update Datadog destination", err, true)
	}
	if env.SetDatadogDestinationEnabled == nil {
		return nil, errors.New("update Datadog destination: empty response from the platform")
	}
	return env.SetDatadogDestinationEnabled, nil
}

// apiErrorPrefix marks errors graphqlclient got from the GraphQL response, as opposed to transport or HTTP failures.
const apiErrorPrefix = "cre api error: "

// classify matches on server message text; verify the wording against the deployed API.
func classify(op string, err error, mayBeNotFound bool) error {
	msg := err.Error()
	lower := strings.ToLower(msg)
	if !strings.HasPrefix(msg, apiErrorPrefix) || strings.Contains(lower, "non-200 status code") {
		return fmt.Errorf("%s: %w", op, err)
	}
	switch {
	case mayBeNotFound && strings.Contains(msg, "NOT_FOUND"):
		return fmt.Errorf("%s: %w", op, ErrNotFound)
	case strings.Contains(lower, "unauthenticated") || strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "token expired") || strings.Contains(lower, "invalid token"):
		return fmt.Errorf("%s: %w", op, ErrUnauthenticated)
	case strings.Contains(lower, "forbidden") || strings.Contains(lower, "permission") ||
		strings.Contains(lower, "disallow"):
		return fmt.Errorf("%s: %w", op, ErrForbidden)
	}
	return fmt.Errorf("%s: %w", op, err)
}
