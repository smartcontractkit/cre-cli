package quotas

import (
	"fmt"
	"sort"
	"strings"

	"github.com/smartcontractkit/cre-cli/internal/quota"
	"github.com/smartcontractkit/cre-cli/internal/ui"
)

const labelWidth = 18

func render(snapshot quota.Snapshot, view View, opts Options, warnings []string) {
	switch view {
	case ViewOrg:
		printOrg(snapshot)
	case ViewRegistry:
		printRegistry(snapshot, opts.RegistryID)
	case ViewOwners:
		printOwnerQuotas(snapshot, opts.Owner)
	default:
		printSummary(snapshot)
	}

	if snapshot.HasStaleContext() {
		ui.Dim("Some registries are missing from your saved user context. Run `cre login` to refresh it.")
		ui.Line()
	}
	for _, warning := range warnings {
		ui.Warning("Some quotas could not be read: " + warning)
	}
}

func printSummary(snapshot quota.Snapshot) {
	ui.Line()
	ui.Bold("Service quotas for your organization")
	ui.Line()

	if snapshot.Organization.LinkedKeys != nil || snapshot.Organization.LinkedKeysUnavailable {
		ui.Bold("Organization")
		if snapshot.Organization.LinkedKeys == nil {
			ui.Warning("Linked-owner quota unavailable")
		} else {
			ui.Print(fmt.Sprintf("  %-*s  %s", labelWidth, "Linked keys", linkedUsage(snapshot.Organization.LinkedKeys)))
		}
		ui.Line()
	}

	if snapshot.Private != nil {
		ui.Bold("Private registry")
		printSummaryPrivate(snapshot.Private, "  ")
		ui.Line()
	}

	for _, registry := range snapshot.Onchain {
		ui.Bold("On-chain registry " + summaryRegistryName(registry))
		printSummaryOwners(registry, "  ")
		ui.Line()
	}

	if snapshot.Organization.LinkedKeys == nil && !snapshot.Organization.LinkedKeysUnavailable &&
		snapshot.Private == nil && len(snapshot.Onchain) == 0 && len(snapshot.Warnings) == 0 {
		ui.Warning("No quotas found for this environment")
		ui.Line()
	}

	if len(snapshot.Onchain) > 0 {
		ui.Dim("Run `cre quotas owners` for per-owner limits.")
		ui.Line()
	}
}

func printSummaryPrivate(registry *quota.PrivateRegistry, indent string) {
	if registry.Families == nil {
		ui.Warning("Workflow quota unavailable")
		return
	}
	if len(registry.Families) == 0 {
		ui.Dim(indent + "No DON families available to your organization")
		return
	}
	printSummaryFamilies(registry.Families, indent)
}

func printSummaryOwners(registry *quota.OnchainRegistry, indent string) {
	if registry.Owners == nil {
		ui.Warning("On-chain workflow quota unavailable")
		return
	}
	if len(registry.Owners) == 0 {
		ui.Dim(indent + "No linked owners. Link one with `cre account link-key`.")
		return
	}
	for _, owner := range registry.Owners {
		ui.Print(indent + quota.Abbreviate(owner.Address))
		if len(owner.Families) == 0 {
			ui.Dim(indent + "  No DON families available to this owner")
			continue
		}
		printSummaryFamilies(owner.Families, indent+"  ")
	}
}

func printSummaryFamilies(families []quota.DonFamily, indent string) {
	sorted := append([]quota.DonFamily(nil), families...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	width := 0
	for _, family := range sorted {
		width = max(width, len(family.Name)+len(" workflows"))
	}
	for _, family := range sorted {
		label := family.Name + " workflows"
		ui.Print(fmt.Sprintf("%s%-*s  %s", indent, width, label, summaryFamilyUsage(family)))
	}
}

func summaryFamilyUsage(family quota.DonFamily) string {
	switch family.State {
	case quota.StateDisabled:
		if family.Current == nil {
			return "disabled"
		}
		return fmt.Sprintf("disabled (%s active)", family.Current)
	case quota.StateUnknown:
		return fmt.Sprintf("usage not measured, %s limit", family.Limit)
	case quota.StateOverLimit:
		return fmt.Sprintf("%s / %s, over limit", family.Current, family.Limit)
	case quota.StateAtLimit:
		return fmt.Sprintf("%s / %s, at limit", family.Current, family.Limit)
	default:
		return fmt.Sprintf("%s / %s, %s remaining", family.Current, family.Limit, family.Limit.Sub(*family.Current))
	}
}

func summaryRegistryName(registry *quota.OnchainRegistry) string {
	if !registry.InUserContext {
		return registry.Label
	}
	return registryName(registry)
}

func printOrg(snapshot quota.Snapshot) {
	ui.Line()
	ui.Bold("Organization quotas")
	ui.Line()

	if snapshot.Organization.LinkedKeys == nil {
		switch {
		case snapshot.Organization.LinkedKeysUnavailable:
			ui.Warning("Linked-owner quota unavailable")
		case len(snapshot.Warnings) == 0:
			ui.Warning("No organization quotas found for this environment")
		}
		ui.Line()
		return
	}

	ui.Print(fmt.Sprintf("  %-*s  %s", labelWidth, "Linked keys", linkedUsage(snapshot.Organization.LinkedKeys)))
	ui.Line()
}

func printRegistry(snapshot quota.Snapshot, registryID string) {
	ui.Line()
	ui.Bold("Registry quotas")
	ui.Line()

	shown := false
	if (registryID == "" || registryID == "private") && snapshot.Private != nil {
		shown = true
		printRegistryHeader(snapshot.Private.Label, snapshot.Private.ID, "off-chain", "")
		printPrivate(snapshot.Private, "  ")
		ui.Line()
	}

	for _, registry := range snapshot.Onchain {
		if registryID != "" && registry.ID != registryID {
			continue
		}
		shown = true
		printRegistryHeader(registry.Label, registry.ID, "on-chain", registry.Address)
		printRegistryOwners(registry, "  ")
		ui.Line()
	}

	if !shown && len(snapshot.Warnings) == 0 {
		ui.Warning("No registry quotas found for this environment")
		ui.Line()
	}
}

func printRegistryHeader(label, id, registryType, address string) {
	ui.Bold(label)
	ui.Dim(fmt.Sprintf("ID:   %s", id))
	ui.Dim(fmt.Sprintf("Type: %s", registryType))
	if address != "" {
		ui.Dim(fmt.Sprintf("Addr: %s", address))
	}
}

func printPrivate(registry *quota.PrivateRegistry, indent string) {
	if registry.Families == nil {
		ui.Warning("Workflow quota unavailable")
		return
	}
	ui.Print("Workflows by DON family:")
	if len(registry.Families) == 0 {
		ui.Dim(indent + "No DON families available to your organization")
		return
	}
	printFamilies(registry.Families, indent)
}

func printRegistryOwners(registry *quota.OnchainRegistry, indent string) {
	if registry.Owners == nil {
		ui.Warning("On-chain workflow quota unavailable")
		return
	}
	ui.Print("Workflows by owner and DON family:")
	if len(registry.Owners) == 0 {
		ui.Dim(indent + "No linked owners. Link one with `cre account link-key`.")
		return
	}
	for _, owner := range registry.Owners {
		ui.Print(indent + owner.Address)
		if len(owner.Families) == 0 {
			ui.Dim(indent + "  No DON families available to this owner")
			continue
		}
		printFamilies(owner.Families, indent+"  ")
	}
}

func printOwnerQuotas(snapshot quota.Snapshot, ownerFilter string) {
	ui.Line()
	ui.Bold("Workflow owner quotas")
	ui.Line()

	shown := false
	unavailable := false
	for _, registry := range snapshot.Onchain {
		if registry.Owners == nil {
			unavailable = true
			continue
		}
		for _, owner := range registry.Owners {
			if ownerFilter != "" && !strings.EqualFold(owner.Address, ownerFilter) {
				continue
			}
			shown = true
			ui.Print(fmt.Sprintf("%s (%s)", owner.Address, registryName(registry)))
			if len(owner.Families) == 0 {
				ui.Dim("  No DON families available to this owner")
				continue
			}
			printFamilies(owner.Families, "  ")
			ui.Line()
		}
	}

	if !shown {
		switch {
		case unavailable:
			ui.Warning("On-chain workflow quota unavailable")
		case ownerFilter != "":
			ui.Warning(fmt.Sprintf("No quotas found for workflow owner %q", ownerFilter))
		case len(snapshot.Warnings) == 0:
			ui.Warning("No workflow owner quotas found for this environment")
		}
	}
	ui.Line()
}

func printFamilies(families []quota.DonFamily, indent string) {
	sorted := append([]quota.DonFamily(nil), families...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	width := 0
	for _, family := range sorted {
		width = max(width, len(family.Name))
	}
	for _, family := range sorted {
		ui.Print(fmt.Sprintf("%s%-*s  %s", indent, width, family.Name, familyUsage(family)))
	}
}

func familyUsage(family quota.DonFamily) string {
	switch family.State {
	case quota.StateDisabled:
		if family.Current == nil {
			return "disabled"
		}
		return fmt.Sprintf("disabled (%s active)", family.Current)
	case quota.StateUnknown:
		return fmt.Sprintf("usage not measured, %s limit", family.Limit)
	case quota.StateOverLimit:
		return fmt.Sprintf("%s / %s active (over limit)", family.Current, family.Limit)
	case quota.StateAtLimit:
		return fmt.Sprintf("%s / %s active, at limit", family.Current, family.Limit)
	default:
		return fmt.Sprintf("%s / %s active, %s remaining", family.Current, family.Limit, family.Limit.Sub(*family.Current))
	}
}

func linkedUsage(linked *quota.UsageLimit) string {
	switch linked.State {
	case quota.StateDisabled:
		return "disabled"
	case quota.StateUnknown:
		return fmt.Sprintf("usage not measured, %s limit", linked.Limit)
	case quota.StateOverLimit:
		return fmt.Sprintf("%s / %s used, over limit", linked.Current, linked.Limit)
	case quota.StateAtLimit:
		return fmt.Sprintf("%s / %s used, at limit", linked.Current, linked.Limit)
	default:
		return fmt.Sprintf("%s / %s used, %s remaining", linked.Current, linked.Limit, linked.Limit.Sub(*linked.Current))
	}
}

func registryName(registry *quota.OnchainRegistry) string {
	if name := strings.TrimPrefix(registry.ID, "onchain:"); name != registry.ID {
		return name
	}
	return registry.Label
}
