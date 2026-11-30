// Package quota turns the service usage limits returned by the CRE API into rows and
// grouped views that the CLI can render. It knows the quota keys and dimensions the CLI
// supports; unknown keys are ignored so new server keys do not break older clients.
package quota

import (
	"strings"

	"github.com/smartcontractkit/cre-cli/internal/client/registryquotaclient"
	"github.com/smartcontractkit/cre-cli/internal/tenantctx"
)

// Key identifies a service quota.
type Key string

const (
	KeyLinkedOwners    Key = Key(registryquotaclient.QuotaKeyLinkedOwnersLimit)
	KeyPrivateWorkflow Key = Key(registryquotaclient.QuotaKeyPrivateWorkflowLimit)
	KeyOnchainWorkflow Key = Key(registryquotaclient.QuotaKeyOnchainWorkflowLimit)
)

// Dimension keys used by the supported quotas.
const (
	DimensionRegistry        = registryquotaclient.DimensionRegistry
	DimensionRegistryAddress = registryquotaclient.DimensionRegistryAddress
	DimensionOwner           = registryquotaclient.DimensionOwner
	DimensionDonFamily       = registryquotaclient.DimensionDonFamily
)

// SubjectType is the thing a quota applies to.
type SubjectType string

const (
	SubjectOrganization  SubjectType = "ORGANIZATION"
	SubjectWorkflowOwner SubjectType = "WORKFLOW_OWNER"
)

// Subject identifies the organization or workflow owner a row applies to.
type Subject struct {
	Type SubjectType `json:"type"`
	ID   string      `json:"id"`
	// RegistryID is set for workflow-owner rows, e.g. "ethereum-mainnet".
	RegistryID string `json:"registryId,omitempty"`
}

// Dimension is one extra key a quota is split by.
type Dimension struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Limit is the effective value of a quota.
//
// PlatformDefault and Source stay empty until the API exposes where the effective value
// came from. They are omitted from JSON rather than guessed.
type Limit struct {
	Effective       registryquotaclient.Amount  `json:"effective"`
	PlatformDefault *registryquotaclient.Amount `json:"platformDefault,omitempty"`
	Source          string                      `json:"source,omitempty"`
}

// Usage is the measured consumption of a quota.
type Usage struct {
	Current     registryquotaclient.Amount `json:"current"`
	Utilization *float64                   `json:"utilization,omitempty"`
	Method      string                     `json:"method"`
}

// UsageMethodExactCount is the measurement method for the allocation quotas the API
// returns today. The API does not report a method, so this is the only value used.
const UsageMethodExactCount = "EXACT_COUNT"

// State summarizes a row for display.
type State string

const (
	StateOK        State = "OK"
	StateNearLimit State = "NEAR_LIMIT"
	StateAtLimit   State = "AT_LIMIT"
	StateOverLimit State = "OVER_LIMIT"
	StateDisabled  State = "DISABLED"
	StateUnknown   State = "UNKNOWN"
)

// Row is one quota for one subject and set of dimensions. It is the JSON unit.
type Row struct {
	Key        Key         `json:"key"`
	Subject    Subject     `json:"subject"`
	Dimensions []Dimension `json:"dimensions"`
	Limit      Limit       `json:"limit"`
	Usage      *Usage      `json:"usage"`
	State      State       `json:"state"`
}

// Dimension returns the value of a dimension, or "" when it is not set.
func (r Row) Dimension(name string) string {
	for _, d := range r.Dimensions {
		if d.Name == name {
			return d.Value
		}
	}
	return ""
}

// MatchesOnchainRegistry reports whether an on-chain workflow row belongs to the
// registry. It matches by registry address first, then by chain name, the same order
// the grouped view uses.
func (r Row) MatchesOnchainRegistry(registry *tenantctx.Registry) bool {
	if r.Key != KeyOnchainWorkflow || registry == nil {
		return false
	}
	chainName := strings.TrimPrefix(registry.ID, "onchain:")
	address := ""
	if registry.Address != nil {
		address = *registry.Address
	}
	if address != "" && strings.EqualFold(r.Dimension(DimensionRegistryAddress), address) {
		return true
	}
	return chainName != "" && strings.EqualFold(r.Dimension(DimensionRegistry), chainName)
}

// Snapshot is everything the CLI could read, in both row and grouped form.
type Snapshot struct {
	Rows         []Row
	Organization Organization
	Private      *PrivateRegistry
	Onchain      []*OnchainRegistry
	// Warnings reports rows the API sent with unusable values, such as a null or
	// negative limit. The row is skipped, and the rest of the snapshot is kept.
	Warnings []string
}

// Organization holds organization-level quotas.
type Organization struct {
	// LinkedKeys is nil when the quota is absent or could not be read.
	LinkedKeys *UsageLimit
	// LinkedKeysUnavailable is true when the API reported that the linked-owner
	// quota could not be read, as opposed to the organization having no on-chain
	// registry.
	LinkedKeysUnavailable bool
}

// UsageLimit is a quota with usage and a limit.
type UsageLimit struct {
	Current *registryquotaclient.Amount
	Limit   registryquotaclient.Amount
	State   State
}

// PrivateRegistry is the off-chain registry. Families is nil when the quota could not
// be read, and empty when the organization has no DON families.
type PrivateRegistry struct {
	ID            string
	Label         string
	InUserContext bool
	Families      []DonFamily
}

// OnchainRegistry is one on-chain registry. Owners is nil when the per-owner quota could
// not be read, and empty when the organization has no linked owners.
type OnchainRegistry struct {
	ID            string
	Label         string
	ChainSelector string
	Address       string
	InUserContext bool
	Owners        []Owner
}

// Owner is one workflow owner in an on-chain registry.
type Owner struct {
	Address  string
	Families []DonFamily
}

// DonFamily is one DON family's usage and limit.
type DonFamily struct {
	Name    string
	Current *registryquotaclient.Amount
	Limit   registryquotaclient.Amount
	State   State
}

// HasStaleContext reports whether a registry is missing from the cached user context.
func (s Snapshot) HasStaleContext() bool {
	if s.Private != nil && !s.Private.InUserContext {
		return true
	}
	for _, r := range s.Onchain {
		if !r.InUserContext {
			return true
		}
	}
	return false
}
