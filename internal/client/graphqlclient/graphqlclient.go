package graphqlclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/machinebox/graphql"
	"github.com/rs/zerolog"

	"github.com/smartcontractkit/cre-cli/internal/auth"
	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/environments"
)

const bufferSeconds = 60

type Client struct {
	client     *graphql.Client
	endpoint   string
	httpClient *http.Client
	creds      *credentials.Credentials
	log        *zerolog.Logger
	auth       *auth.OAuthService
}

func New(creds *credentials.Credentials, environmentSet *environments.EnvironmentSet, l *zerolog.Logger) *Client {
	httpClient := &http.Client{Transport: &statusCheckTransport{base: http.DefaultTransport, log: l}}
	gqlClient := graphql.NewClient(environmentSet.GraphQLURL, graphql.WithHTTPClient(httpClient))
	gqlClient.Log = func(s string) {
		// Redact Authorization header to prevent token leakage in logs
		redacted := redactSensitiveHeaders(s)
		l.Debug().Str("client", "GraphQL").Msg(redacted)
	}

	return &Client{
		client:     gqlClient,
		endpoint:   environmentSet.GraphQLURL,
		httpClient: httpClient,
		creds:      creds,
		log:        l,
		auth:       auth.NewOAuthService(environmentSet),
	}
}

func (c *Client) Execute(ctx context.Context, req *graphql.Request, resp any) error {
	headers, err := c.prepare(ctx)
	if err != nil {
		return err
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Set(key, value)
		}
	}
	err = c.client.Run(ctx, req, resp)
	if err != nil {
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) {
			return statusErr
		}
		if strings.HasPrefix(err.Error(), "graphql: ") {
			return errors.New(strings.Replace(err.Error(), "graphql: ", "cre api error: ", 1))
		}
		return err
	}
	return nil
}

// GraphQLError is one GraphQL error with its path and extensions. ExecuteAll returns
// every entry so callers can locate what failed instead of searching error text.
type GraphQLError struct {
	Message    string         `json:"message"`
	Path       []any          `json:"path"`
	Extensions map[string]any `json:"extensions"`
}

func (e *GraphQLError) Error() string { return "cre api error: " + e.Message }

// ExecuteAll runs a GraphQL query and returns every GraphQL error. Callers use it when
// a partial response must distinguish which parts failed; machinebox/graphql keeps only
// the first error. The response data is decoded even when errors are present. A
// transport or HTTP status error is returned as err.
func (c *Client) ExecuteAll(ctx context.Context, query string, variables map[string]any, resp any) ([]error, error) {
	headers, err := c.prepare(ctx)
	if err != nil {
		return nil, err
	}

	payload, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables,omitempty"`
	}{Query: query, Variables: variables})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Set(key, value)
		}
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json; charset=utf-8")

	c.log.Debug().Str("client", "GraphQL").Str("query", query).Msg("GraphQL query")
	res, err := c.httpClient.Do(req)
	if err != nil {
		// http.Client wraps transport errors in *url.Error. Unwrap the API status so
		// callers can identify auth failures and the endpoint URL stays out of the
		// message.
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) {
			return nil, statusErr
		}
		return nil, err
	}
	defer res.Body.Close()

	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []GraphQLError  `json:"errors"`
	}
	if err := json.NewDecoder(res.Body).Decode(&envelope); err != nil {
		return nil, err
	}
	if resp != nil && len(envelope.Data) > 0 && string(envelope.Data) != "null" {
		if err := json.Unmarshal(envelope.Data, resp); err != nil {
			return nil, err
		}
	}

	errs := make([]error, 0, len(envelope.Errors))
	for i := range envelope.Errors {
		errs = append(errs, &envelope.Errors[i])
	}
	return errs, nil
}

func (c *Client) prepare(ctx context.Context) (http.Header, error) {
	if c.creds == nil {
		return nil, fmt.Errorf("credentials not provided")
	}
	if err := c.RefreshTokenIfNeeded(ctx); err != nil {
		return nil, err
	}

	headers := http.Header{}
	headers.Set("User-Agent", "cre-cli")
	switch c.creds.AuthType {
	case credentials.AuthTypeApiKey:
		if c.creds.APIKey != "" {
			headers.Set("Authorization", "Apikey "+c.creds.APIKey)
		}
	default:
		if c.creds.Tokens != nil && c.creds.Tokens.AccessToken != "" {
			headers.Set("Authorization", "Bearer "+c.creds.Tokens.AccessToken)
		}
	}
	return headers, nil
}

func (c *Client) refreshTokens(ctx context.Context) error {
	if c.creds == nil || c.creds.Tokens == nil || c.creds.Tokens.RefreshToken == "" {
		return fmt.Errorf("no refresh token available")
	}
	c.log.Debug().Msg("refreshing tokens")
	newTokens, err := c.auth.RefreshToken(ctx, c.creds.Tokens)
	if err != nil {
		return fmt.Errorf("token refresh failed: %w", err)
	}
	c.log.Debug().Msg("token refreshed")
	c.creds.Tokens = newTokens
	if err := credentials.SaveCredentials(newTokens); err != nil {
		c.log.Error().Err(err).Msg("failed to save credentials")
		return err
	}
	c.log.Debug().Msg("refreshed tokens saved to disk")
	return nil
}

// ErrTokenRefresh marks refresh failures, which must not be retried: a rotated refresh token can't be reused.
var ErrTokenRefresh = errors.New("token validity check failed")

func (c *Client) RefreshTokenIfNeeded(ctx context.Context) error {
	if err := c.refreshIfExpiring(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrTokenRefresh, err)
	}
	return nil
}

func (c *Client) refreshIfExpiring(ctx context.Context) error {
	if c.creds == nil || c.creds.Tokens == nil || c.creds.Tokens.AccessToken == "" {
		return nil
	}
	parts := strings.Split(c.creds.Tokens.AccessToken, ".")
	if len(parts) < 2 {
		return fmt.Errorf("invalid JWT token format")
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("failed to decode JWT payload: %w", err)
	}

	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return fmt.Errorf("failed to unmarshal JWT claims: %w", err)
	}

	if time.Now().Unix() >= claims.Exp-bufferSeconds {
		c.log.Debug().Msg("token expired or approaching expiration, refreshing")
		return c.refreshTokens(ctx)
	}

	return nil
}

// sensitiveHeaderPattern matches Authorization header values in log output
// Matches patterns like: Authorization:[Bearer xxx] or Authorization:[Apikey xxx]
var sensitiveHeaderPattern = regexp.MustCompile(`(Authorization:\[)[^\]]+(\])`)

var sensitiveVariablePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(apiKey:)[^\s\]]+`),
	regexp.MustCompile(`("apiKey"\s*:\s*")[^"]*(")`),
}

// redactSensitiveHeaders redacts auth headers and apiKey variables from log messages.
func redactSensitiveHeaders(s string) string {
	s = sensitiveHeaderPattern.ReplaceAllString(s, "${1}[REDACTED]${2}")
	s = sensitiveVariablePatterns[0].ReplaceAllString(s, "${1}[REDACTED]")
	s = sensitiveVariablePatterns[1].ReplaceAllString(s, "${1}[REDACTED]${2}")
	return s
}
