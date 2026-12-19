package whoami

import (
	"context"
	"fmt"
	"time"

	"github.com/machinebox/graphql"
	"github.com/rs/zerolog"
	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/environments"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/ui"
)

func New(runtimeCtx *runtime.Context) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "whoami",
		Short: "Show your current account details",
		Long:  "Fetches your account details (email and organization ID) and shows when you last ran cre login.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			h := NewHandler(runtimeCtx)
			return h.Execute(cmd.Context())
		},
	}
	return cmd
}

type Handler struct {
	log            *zerolog.Logger
	credentials    *credentials.Credentials
	environmentSet *environments.EnvironmentSet
}

func NewHandler(ctx *runtime.Context) *Handler {
	return &Handler{
		log:            ctx.Logger,
		credentials:    ctx.Credentials,
		environmentSet: ctx.EnvironmentSet,
	}
}

func (h *Handler) Execute(ctx context.Context) error {
	var query string
	if h.credentials.APIKey == "" {
		query = `
        query GetWhoamiDetails {
            getAccountDetails {
                emailAddress
            }
            getOrganization {
                displayName
				organizationId
            }
        }`
	} else {
		query = `
        query GetWhoamiDetails {
            getOrganization {
                displayName
				organizationId
            }
        }`
	}

	client := graphqlclient.New(h.credentials, h.environmentSet, h.log)
	req := graphql.NewRequest(query)

	var respEnvelope struct {
		GetAccountDetails *struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"getAccountDetails"`
		GetOrganization struct {
			DisplayName    string `json:"displayName"`
			OrganizationID string `json:"organizationId"`
		} `json:"getOrganization"`
	}

	spinner := ui.GlobalSpinner()
	spinner.Start("Fetching account details...")
	err := client.Execute(ctx, req, &respEnvelope)
	spinner.Stop()

	if err != nil {
		return fmt.Errorf("graphql request failed: %w", err)
	}

	// Get deployment access status
	deployAccess, err := h.credentials.GetDeploymentAccessStatus()
	if err != nil {
		h.log.Debug().Err(err).Msg("failed to get deployment access status")
	}

	ui.Line()
	ui.Title("Account Details")
	ui.EnvContext(h.environmentSet.EnvLabel())

	details := fmt.Sprintf("Organization ID:   %s\nOrganization Name: %s",
		respEnvelope.GetOrganization.OrganizationID,
		respEnvelope.GetOrganization.DisplayName)

	if respEnvelope.GetAccountDetails != nil {
		details = fmt.Sprintf("Email:             %s\n%s",
			respEnvelope.GetAccountDetails.EmailAddress,
			details)
	}

	// Add deployment access status
	if deployAccess != nil && deployAccess.HasAccess {
		details = fmt.Sprintf("%s\nDeploy Access:     Enabled", details)
	} else {
		details = fmt.Sprintf("%s\nDeploy Access:     Not enabled", details)
	}

	// API keys have no session; a browser sign-in does, and it expires.
	if h.credentials.APIKey == "" {
		details = fmt.Sprintf("%s\nSigned in:         %s", details, signedIn(h.credentials.Tokens, time.Now()))
	}

	ui.Box(details)
	ui.Line()

	return nil
}

// signedIn describes when `cre login` last completed, so long-running hosts can tell how old the session is.
func signedIn(tokens *credentials.CreLoginTokenSet, now time.Time) string {
	if tokens == nil || tokens.LoggedInAt.IsZero() {
		return "unknown (run 'cre login' to record it)"
	}

	at := tokens.LoggedInAt.UTC()
	days := int(now.Sub(at).Hours() / 24)

	var ago string
	switch {
	case days <= 0:
		ago = "today"
	case days == 1:
		ago = "1 day ago"
	default:
		ago = fmt.Sprintf("%d days ago", days)
	}

	return fmt.Sprintf("%s (%s)", at.Format("2006-01-02 15:04 MST"), ago)
}
