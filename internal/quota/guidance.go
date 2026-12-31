package quota

import "fmt"

// ServiceQuotasURL is the CRE service-quotas documentation. The anchor explains how
// to request a quota increase.
const ServiceQuotasURL = "https://docs.chain.link/cre/service-quotas#quota-increases"

// IncreaseHint explains how to inspect quota usage and request a higher limit.
const IncreaseHint = "To request a higher limit, see " + ServiceQuotasURL

// LimitReachedError reports that an operation would exceed a workflow quota.
type LimitReachedError struct {
	DonFamily string
	Current   uint32
	Limit     uint32
}

func (e *LimitReachedError) Error() string {
	return fmt.Sprintf(
		"workflow limit reached for DON %s: %d/%d active workflows. View your current usage with `cre quotas`. %s",
		e.DonFamily, e.Current, e.Limit, IncreaseHint,
	)
}
