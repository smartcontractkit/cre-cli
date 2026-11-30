package quotas

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/smartcontractkit/cre-cli/internal/quota"
)

// Report is the JSON output of every quotas command. The rows are the same regardless
// of the command view, so consumers can use one schema for every scope.
type Report struct {
	OrganizationID string      `json:"organizationId,omitempty"`
	GeneratedAt    string      `json:"generatedAt"`
	Quotas         []quota.Row `json:"quotas"`
	Warnings       []string    `json:"warnings,omitempty"`
}

func writeReport(snapshot quota.Snapshot, orgID string, warnings []string) error {
	report := Report{
		OrganizationID: orgID,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
		Quotas:         snapshot.Rows,
		Warnings:       warnings,
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}
