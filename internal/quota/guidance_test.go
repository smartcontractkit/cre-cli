package quota_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/smartcontractkit/cre-cli/internal/quota"
)

func TestLimitReachedErrorPointsAtQuotasAndIncreaseDocs(t *testing.T) {
	err := &quota.LimitReachedError{DonFamily: "zone-a", Current: 5, Limit: 5}

	assert.Contains(t, err.Error(), "workflow limit reached for DON zone-a: 5/5 active workflows")
	assert.Contains(t, err.Error(), "cre quotas")
	assert.Contains(t, err.Error(), quota.ServiceQuotasURL)
}
