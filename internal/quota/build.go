package quota

import (
	"fmt"
	"sort"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/smartcontractkit/cre-cli/internal/client/registryquotaclient"
	"github.com/smartcontractkit/cre-cli/internal/registrytype"
	"github.com/smartcontractkit/cre-cli/internal/tenantctx"
)

// Build turns the API limits into catalog rows and the grouped views the command
// renders. failed lists the quota keys the API could not read.
func Build(orgID string, limits *registryquotaclient.Quotas, registries []*tenantctx.Registry, failed map[Key]bool) Snapshot {
	snapshot := Snapshot{Rows: []Row{}, Warnings: []string{}}
	if limits == nil {
		return snapshot
	}

	if linked := findLinked(limits.OwnerLimits); linked != nil {
		if !linked.TotalLimit.Valid() {
			snapshot.Warnings = append(snapshot.Warnings, invalidLimitWarning(linked.QuotaKey))
		} else {
			state := StateFor(linked.CurrentValue, linked.TotalLimit)
			snapshot.Organization.LinkedKeys = &UsageLimit{
				Current: linked.CurrentValue,
				Limit:   linked.TotalLimit,
				State:   state,
			}
			snapshot.Rows = append(snapshot.Rows, Row{
				Key:        KeyLinkedOwners,
				Subject:    Subject{Type: SubjectOrganization, ID: orgID},
				Dimensions: []Dimension{},
				Limit:      Limit{Effective: linked.TotalLimit},
				Usage:      newUsage(linked.CurrentValue, linked.TotalLimit),
				State:      state,
			})
		}
	} else if failed[KeyLinkedOwners] {
		snapshot.Organization.LinkedKeysUnavailable = true
	}

	families, privateRows, privateInvalid := privateQuotas(orgID, limits.RegistryLimits, &snapshot.Warnings)
	snapshot.Rows = append(snapshot.Rows, privateRows...)
	snapshot.Private = privateView(registries, families, privateInvalid, failed)

	groups := onchainGroups(limits.RegistryLimits, &snapshot.Warnings)
	onchainViews, onchainRows := onchainViews(orgID, registries, groups, failed)
	snapshot.Onchain = onchainViews
	snapshot.Rows = append(snapshot.Rows, onchainRows...)

	return snapshot
}

func invalidLimitWarning(key string) string {
	return fmt.Sprintf("skipped quota %s: invalid limit", key)
}

// StateFor summarizes usage against a limit.
func StateFor(current *registryquotaclient.Amount, limit registryquotaclient.Amount) State {
	if !limit.Valid() {
		return StateUnknown
	}
	if limit.IsZero() {
		return StateDisabled
	}
	if current == nil || !current.Valid() {
		return StateUnknown
	}
	switch {
	case current.Cmp(limit) > 0:
		return StateOverLimit
	case current.Cmp(limit) == 0:
		return StateAtLimit
	case nearLimit(*current, limit):
		return StateNearLimit
	default:
		return StateOK
	}
}

func findLinked(limits []registryquotaclient.ServiceUsageLimit) *registryquotaclient.ServiceUsageLimit {
	for i := range limits {
		if limits[i].QuotaKey == string(KeyLinkedOwners) {
			return &limits[i]
		}
	}
	return nil
}

// privateQuotas returns the private registry's per-DON-family quota and its catalog
// rows. The API repeats the organization-wide usage on every family.
func privateQuotas(orgID string, limits []registryquotaclient.ServiceUsageLimit, warnings *[]string) ([]DonFamily, []Row, bool) {
	type entry struct {
		registry string
		family   DonFamily
	}
	entries := []entry{}
	invalid := false
	for _, limit := range limits {
		if limit.QuotaKey != string(KeyPrivateWorkflow) {
			continue
		}
		if !limit.TotalLimit.Valid() {
			invalid = true
			*warnings = append(*warnings, invalidLimitWarning(limit.QuotaKey))
			continue
		}
		registry := limit.Dimension(DimensionRegistry)
		if registry == "" {
			registry = "private"
		}
		entries = append(entries, entry{registry: registry, family: donFamily(limit)})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].family.Name < entries[j].family.Name })

	families := make([]DonFamily, 0, len(entries))
	rows := make([]Row, 0, len(entries))
	for _, e := range entries {
		families = append(families, e.family)
		rows = append(rows, Row{
			Key:     KeyPrivateWorkflow,
			Subject: Subject{Type: SubjectOrganization, ID: orgID},
			Dimensions: []Dimension{
				{Name: DimensionRegistry, Value: e.registry},
				{Name: DimensionDonFamily, Value: e.family.Name},
			},
			Limit: Limit{Effective: e.family.Limit},
			Usage: newUsage(e.family.Current, e.family.Limit),
			State: e.family.State,
		})
	}
	return families, rows, invalid
}

func privateView(registries []*tenantctx.Registry, families []DonFamily, invalid bool, failed map[Key]bool) *PrivateRegistry {
	var reg *tenantctx.Registry
	for _, r := range registries {
		if registrytype.Type(r.Type) == registrytype.OffChain {
			reg = r
			break
		}
	}
	if reg == nil {
		if len(families) == 0 {
			return nil
		}
		return &PrivateRegistry{
			ID:            "private",
			Label:         "Private (Chainlink-hosted)",
			InUserContext: false,
			Families:      families,
		}
	}
	view := &PrivateRegistry{
		ID:            reg.ID,
		Label:         reg.Label,
		InUserContext: true,
		Families:      families,
	}
	if (failed[KeyPrivateWorkflow] || invalid) && len(families) == 0 {
		view.Families = nil
	}
	return view
}

// onchainGroup is the quota of one on-chain registry, keyed by the dimensions the API
// returns. It may not be in the cached user context yet.
type onchainGroup struct {
	registry string
	address  string
	owners   map[string]*ownerQuotas
	// invalid is true when at least one row for this registry had an unusable limit.
	invalid bool
}

// ownerQuotas keeps the first address casing the API returned for an owner. Owners are
// keyed case-insensitively so the same address cannot appear twice.
type ownerQuotas struct {
	address  string
	families []DonFamily
}

func onchainGroups(limits []registryquotaclient.ServiceUsageLimit, warnings *[]string) []*onchainGroup {
	groups := []*onchainGroup{}
	index := map[string]*onchainGroup{}
	for _, limit := range limits {
		if limit.QuotaKey != string(KeyOnchainWorkflow) {
			continue
		}
		registry := limit.Dimension(DimensionRegistry)
		address := limit.Dimension(DimensionRegistryAddress)
		key := strings.ToLower(address)
		if key == "" {
			key = "registry:" + registry
		}
		group, ok := index[key]
		if !ok {
			group = &onchainGroup{registry: registry, address: address, owners: map[string]*ownerQuotas{}}
			index[key] = group
			groups = append(groups, group)
		}
		if !limit.TotalLimit.Valid() {
			group.invalid = true
			*warnings = append(*warnings, invalidLimitWarning(limit.QuotaKey))
			continue
		}
		owner := limit.Dimension(DimensionOwner)
		ownerKey := strings.ToLower(owner)
		entry, ok := group.owners[ownerKey]
		if !ok {
			entry = &ownerQuotas{address: owner}
			group.owners[ownerKey] = entry
		}
		entry.families = append(entry.families, donFamily(limit))
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].registry != groups[j].registry {
			return groups[i].registry < groups[j].registry
		}
		return strings.ToLower(groups[i].address) < strings.ToLower(groups[j].address)
	})
	return groups
}

func onchainViews(orgID string, registries []*tenantctx.Registry, groups []*onchainGroup, failed map[Key]bool) ([]*OnchainRegistry, []Row) {
	views := []*OnchainRegistry{}
	used := make([]bool, len(groups))

	for _, reg := range registries {
		if registrytype.Type(reg.Type) != registrytype.OnChain {
			continue
		}
		view := &OnchainRegistry{
			ID:            reg.ID,
			Label:         reg.Label,
			InUserContext: true,
		}
		if reg.ChainSelector != nil {
			view.ChainSelector = *reg.ChainSelector
		}
		if reg.Address != nil {
			view.Address = *reg.Address
		}
		if i := matchOnchain(groups, reg); i >= 0 {
			used[i] = true
			view.Owners = groups[i].ownerList()
			if (failed[KeyOnchainWorkflow] || groups[i].invalid) && len(view.Owners) == 0 {
				view.Owners = nil
			}
		} else if failed[KeyOnchainWorkflow] {
			view.Owners = nil
		} else {
			view.Owners = []Owner{}
		}
		views = append(views, view)
	}

	for i, group := range groups {
		if used[i] {
			continue
		}
		owners := group.ownerList()
		if group.invalid && len(owners) == 0 {
			owners = nil
		}
		views = append(views, &OnchainRegistry{
			ID:            onchainID(group),
			Label:         onchainLabel(group),
			Address:       group.address,
			InUserContext: false,
			Owners:        owners,
		})
	}

	rows := []Row{}
	for _, group := range groups {
		for _, owner := range group.ownerList() {
			for _, family := range owner.Families {
				rows = append(rows, Row{
					Key: KeyOnchainWorkflow,
					Subject: Subject{
						Type:       SubjectWorkflowOwner,
						ID:         owner.Address,
						RegistryID: group.registry,
					},
					Dimensions: []Dimension{
						{Name: DimensionRegistry, Value: group.registry},
						{Name: DimensionRegistryAddress, Value: group.address},
						{Name: DimensionOwner, Value: owner.Address},
						{Name: DimensionDonFamily, Value: family.Name},
					},
					Limit: Limit{Effective: family.Limit},
					Usage: newUsage(family.Current, family.Limit),
					State: family.State,
				})
			}
		}
	}
	return views, rows
}

func donFamily(limit registryquotaclient.ServiceUsageLimit) DonFamily {
	current := limit.CurrentValue
	total := limit.TotalLimit
	return DonFamily{
		Name:    limit.Dimension(DimensionDonFamily),
		Current: current,
		Limit:   total,
		State:   StateFor(current, total),
	}
}

func (g *onchainGroup) ownerList() []Owner {
	owners := make([]Owner, 0, len(g.owners))
	for _, entry := range g.owners {
		sorted := append([]DonFamily(nil), entry.families...)
		sortFamilies(sorted)
		owners = append(owners, Owner{Address: entry.address, Families: sorted})
	}
	sort.Slice(owners, func(i, j int) bool {
		return strings.ToLower(owners[i].Address) < strings.ToLower(owners[j].Address)
	})
	return owners
}

func sortFamilies(families []DonFamily) {
	sort.Slice(families, func(i, j int) bool { return families[i].Name < families[j].Name })
}

func onchainID(group *onchainGroup) string {
	if group.registry != "" {
		return "onchain:" + group.registry
	}
	return "onchain:" + strings.ToLower(group.address)
}

func onchainLabel(group *onchainGroup) string {
	if group.registry != "" {
		return group.registry + " (" + Abbreviate(group.address) + ")"
	}
	return Abbreviate(group.address)
}

func matchOnchain(groups []*onchainGroup, reg *tenantctx.Registry) int {
	chainName := strings.TrimPrefix(reg.ID, "onchain:")
	address := ""
	if reg.Address != nil {
		address = *reg.Address
	}
	for i, group := range groups {
		if group.address != "" && address != "" && strings.EqualFold(group.address, address) {
			return i
		}
	}
	for i, group := range groups {
		if group.registry != "" && chainName != "" && strings.EqualFold(group.registry, chainName) {
			return i
		}
	}
	return -1
}

func newUsage(current *registryquotaclient.Amount, limit registryquotaclient.Amount) *Usage {
	if current == nil || !current.Valid() || !limit.Valid() {
		return nil
	}
	return &Usage{
		Current:     *current,
		Utilization: utilization(*current, limit),
		Method:      UsageMethodExactCount,
	}
}

func utilization(current, limit registryquotaclient.Amount) *float64 {
	if !current.Valid() || !limit.Valid() || limit.IsZero() {
		return nil
	}
	value, _ := current.Div(limit.Decimal).Float64()
	return &value
}

// nearLimit reports whether usage is at least 80% of the limit.
func nearLimit(current, limit registryquotaclient.Amount) bool {
	five := decimal.NewFromInt(5)
	four := decimal.NewFromInt(4)
	return current.Mul(five).Cmp(limit.Mul(four)) >= 0
}

// Abbreviate shortens an address for display.
func Abbreviate(addr string) string {
	if len(addr) <= 10 {
		return addr
	}
	return addr[:6] + "..." + addr[len(addr)-4:]
}
