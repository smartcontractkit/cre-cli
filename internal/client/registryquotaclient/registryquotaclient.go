// Package registryquotaclient fetches registry quotas (workflow and linked-owner usage
// against the effective limits) from the CRE API.
package registryquotaclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/machinebox/graphql"
	"github.com/shopspring/decimal"

	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
)

const query = `query GetRegistryQuotas {
  getRegistryQuotas {
    registryLimits {
      quotaKey
      service
      dimensions { key value }
      currentValue
      totalLimit
    }
    ownerLimits {
      quotaKey
      service
      dimensions { key value }
      currentValue
      totalLimit
    }
  }
}`

// Quota keys, see https://docs.chain.link/cre/service-quotas.
const (
	QuotaKeyPrivateWorkflowLimit = "PerOrg.PrivateRegistry.WorkflowLimit"
	QuotaKeyOnchainWorkflowLimit = "PerOwner.OnchainRegistry.WorkflowLimit"
	QuotaKeyLinkedOwnersLimit    = "PerOrg.OnchainRegistry.LinkedKeyLimit"
)

// Quota dimension keys. Each limit identifies where it applies by these.
const (
	DimensionRegistry        = "registry"
	DimensionRegistryAddress = "registryAddress"
	DimensionOwner           = "owner"
	DimensionDonFamily       = "donFamily"
)

// ErrPermissionDenied is returned when the caller lacks both the CRE limits and the
// owner address permissions.
var ErrPermissionDenied = errors.New("you do not have permission to read registry quotas (requires platform:limits:read/cre or platform:owner_address:read)")

// Executor runs a GraphQL request. It is satisfied by graphqlclient.Client.
type Executor interface {
	Execute(ctx context.Context, req *graphql.Request, resp any) error
}

// MultiExecutor runs a GraphQL query and returns every GraphQL error. When a client
// implements it, Fetch uses it so a partial response names every failed quota, not just
// the first one.
type MultiExecutor interface {
	ExecuteAll(ctx context.Context, query string, variables map[string]any, resp any) ([]error, error)
}

// Quotas is the getRegistryQuotas result. A quota that could not be read is left out of
// its list; a *PartialError names at least one such quota.
type Quotas struct {
	RegistryLimits []ServiceUsageLimit `json:"registryLimits"`
	OwnerLimits    []ServiceUsageLimit `json:"ownerLimits"`
}

// ServiceUsageLimit is one registry quota: usage and limit for a set of dimensions.
type ServiceUsageLimit struct {
	QuotaKey     string           `json:"quotaKey"`
	Service      string           `json:"service"`
	Dimensions   []QuotaDimension `json:"dimensions"`
	CurrentValue *Amount          `json:"currentValue"`
	TotalLimit   Amount           `json:"totalLimit"`
}

// Dimension returns the value of a dimension, or "" when it is not set.
func (l ServiceUsageLimit) Dimension(key string) string {
	for _, d := range l.Dimensions {
		if d.Key == key {
			return d.Value
		}
	}
	return ""
}

// QuotaDimension places a limit, e.g. registry or donFamily.
type QuotaDimension struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Amount is a non-negative decimal amount of quota units, sent by the API as a string
// (e.g. "25" or "0.5"). It marshals as a JSON number.
//
// A null, malformed or negative value is kept as an invalid amount instead of failing
// the whole response, so one bad row does not drop the other quotas. Callers skip rows
// with an invalid limit and fall back to unknown usage for an invalid current value.
type Amount struct {
	decimal.Decimal
	valid bool
}

// Valid reports whether the API sent a usable non-negative amount.
func (a Amount) Valid() bool { return a.valid }

// UnmarshalJSON reads the API's string form of a decimal amount. Invalid values are
// marked invalid rather than returned as errors.
func (a *Amount) UnmarshalJSON(raw []byte) error {
	a.Decimal = decimal.Zero
	a.valid = false
	if string(raw) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	d, err := decimal.NewFromString(s)
	if err != nil || d.IsNegative() {
		return nil
	}
	a.Decimal = d
	a.valid = true
	return nil
}

// MarshalJSON writes the amount as a JSON number, or null when it is invalid.
func (a Amount) MarshalJSON() ([]byte, error) {
	if !a.valid {
		return []byte("null"), nil
	}
	return []byte(a.String()), nil
}

// Sub returns a-b.
func (a Amount) Sub(b Amount) Amount {
	return Amount{Decimal: a.Decimal.Sub(b.Decimal), valid: a.valid && b.valid}
}

// Cmp compares a and b, returning -1, 0 or +1.
func (a Amount) Cmp(b Amount) int {
	return a.Decimal.Cmp(b.Decimal)
}

// IsZero reports whether the amount is zero.
func (a Amount) IsZero() bool {
	return a.Decimal.IsZero()
}

// PartialError is returned together with the quotas when the API returned data but
// could not read at least one quota. Unreadable quotas are missing from the lists.
type PartialError struct {
	Errs []error
}

func (e *PartialError) Error() string   { return joinErrors(e.Errs) }
func (e *PartialError) Unwrap() []error { return e.Errs }

// FailedQuotaKeys returns the quotas named in a partial error. Structured GraphQL
// errors are read from their quotaKey extension or, when it is absent, from the list
// path. Plain errors fall back to the message text.
func FailedQuotaKeys(err error) []string {
	if err == nil {
		return nil
	}

	found := map[string]bool{}
	errs := []error{err}
	var partial *PartialError
	if errors.As(err, &partial) {
		errs = partial.Errs
	}
	for _, e := range errs {
		for _, key := range keysFromError(e) {
			found[key] = true
		}
	}

	// Plain errors, such as those from a fallback client, only carry a message.
	msg := err.Error()
	for _, key := range knownQuotaKeys {
		if strings.Contains(msg, key) {
			found[key] = true
		}
	}

	keys := make([]string, 0, len(found))
	for _, key := range knownQuotaKeys {
		if found[key] {
			keys = append(keys, key)
		}
	}
	return keys
}

var knownQuotaKeys = []string{
	QuotaKeyPrivateWorkflowLimit,
	QuotaKeyOnchainWorkflowLimit,
	QuotaKeyLinkedOwnersLimit,
}

func keysFromError(err error) []string {
	var gqlErr *graphqlclient.GraphQLError
	if !errors.As(err, &gqlErr) {
		return nil
	}
	if key, ok := gqlErr.Extensions["quotaKey"].(string); ok && key != "" {
		return []string{key}
	}
	return keysFromPath(gqlErr.Path)
}

// keysFromPath maps a list-level error path to the quotas that list contains. A quota
// error normally names its key in extensions; this is the fallback when it does not.
func keysFromPath(path []any) []string {
	for _, part := range path {
		name, ok := part.(string)
		if !ok {
			continue
		}
		switch name {
		case "registryLimits":
			return []string{QuotaKeyPrivateWorkflowLimit, QuotaKeyOnchainWorkflowLimit}
		case "ownerLimits":
			return []string{QuotaKeyLinkedOwnersLimit}
		}
	}
	return nil
}

// Fetch reads the registry quotas of the caller's organization.
//
// On success it returns the quotas and a nil error. When the API returned data with
// errors, it returns the quotas and a *PartialError. Otherwise it returns nil and an
// error, which is ErrPermissionDenied when the caller lacks the required permission.
func Fetch(ctx context.Context, client Executor) (*Quotas, error) {
	var resp struct {
		GetRegistryQuotas *Quotas `json:"getRegistryQuotas"`
	}

	if multi, ok := client.(MultiExecutor); ok {
		errs, err := multi.ExecuteAll(ctx, query, nil, &resp)
		if err != nil {
			return nil, classify(err)
		}
		return result(resp.GetRegistryQuotas, errs)
	}

	err := client.Execute(ctx, graphql.NewRequest(query), &resp)
	if err == nil {
		return result(resp.GetRegistryQuotas, nil)
	}

	// The GraphQL client still decodes data when the response also carries errors.
	if resp.GetRegistryQuotas != nil {
		return resp.GetRegistryQuotas, &PartialError{Errs: []error{err}}
	}
	return nil, classify(err)
}

func result(quotas *Quotas, errs []error) (*Quotas, error) {
	if len(errs) == 0 {
		if quotas == nil {
			return nil, errors.New("CRE API returned no registry quotas")
		}
		return quotas, nil
	}

	// An auth error is terminal: report it so the caller can point at re-login,
	// regardless of whether the API also sent empty lists.
	if firstAuthError(errs) != nil {
		return nil, classifyErrors(errs)
	}

	// Keep a partial result when at least one quota could be read. If everything is
	// empty and the API reported a permission problem, the command must fail instead
	// of reporting an empty organization.
	if quotas != nil && hasRows(quotas) {
		return quotas, &PartialError{Errs: errs}
	}
	if hasPermissionError(errs) {
		return nil, classifyErrors(errs)
	}
	if quotas != nil {
		return quotas, &PartialError{Errs: errs}
	}
	return nil, classifyErrors(errs)
}

func hasRows(quotas *Quotas) bool {
	return len(quotas.RegistryLimits) > 0 || len(quotas.OwnerLimits) > 0
}

func hasPermissionError(errs []error) bool {
	for _, err := range errs {
		if isPermissionError(err) {
			return true
		}
	}
	return false
}

// isPermissionError reports a quota-permission problem. A 401/403 is an auth error,
// not a missing permission, and is handled separately so the caller keeps the login
// hint.
func isPermissionError(err error) bool {
	var gqlErr *graphqlclient.GraphQLError
	if errors.As(err, &gqlErr) {
		if code, ok := gqlErr.Extensions["code"].(string); ok && strings.EqualFold(code, "UNAUTHORIZED") {
			return true
		}
	}
	msg := err.Error()
	return strings.Contains(msg, "platform:limits:read") ||
		strings.Contains(msg, "platform:owner_address:read")
}

func classify(err error) error {
	return classifyErrors([]error{err})
}

func firstAuthError(errs []error) error {
	for _, err := range errs {
		if graphqlclient.IsAuthError(err) {
			return err
		}
	}
	return nil
}

func classifyErrors(errs []error) error {
	if err := firstAuthError(errs); err != nil {
		return err
	}
	if len(errs) == 1 {
		err := errs[0]
		if isPermissionError(err) {
			return fmt.Errorf("%w: %w", ErrPermissionDenied, err)
		}
		return fmt.Errorf("fetch registry quotas: %w", err)
	}

	msg := joinErrors(errs)
	if hasPermissionError(errs) {
		return fmt.Errorf("%w: %s", ErrPermissionDenied, msg)
	}
	return fmt.Errorf("fetch registry quotas: %s", msg)
}

func joinErrors(errs []error) string {
	messages := make([]string, len(errs))
	for i, err := range errs {
		messages[i] = err.Error()
	}
	return strings.Join(messages, "; ")
}
