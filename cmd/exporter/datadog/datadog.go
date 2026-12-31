package datadog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/smartcontractkit/cre-cli/internal/client/exportdestinationclient"
	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/settings"
	"github.com/smartcontractkit/cre-cli/internal/ui"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

var ErrCancelled = errors.New("cancelled; no changes were made")

const APIKeyEnvVar = "CRE_DATADOG_API_KEY"

const maxKeyInputBytes = 1024

func New(runtimeContext *runtime.Context) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "datadog",
		Short: "Manage the Datadog export destination",
		Long:  "Manage the Datadog export destination. Requires an organization admin signed in with 'cre login'.",
	}

	cmd.AddCommand(newGetCmd(runtimeContext))
	cmd.AddCommand(newSetCmd(runtimeContext))
	cmd.AddCommand(newToggleCmd(runtimeContext, true))
	cmd.AddCommand(newToggleCmd(runtimeContext, false))

	return cmd
}

type destinationAPI interface {
	Get(ctx context.Context) (*exportdestinationclient.Destination, error)
	Upsert(ctx context.Context, in exportdestinationclient.UpsertInput) (*exportdestinationclient.Destination, error)
	SetEnabled(ctx context.Context, enabled bool) (*exportdestinationclient.Destination, error)
}

type Handler struct {
	credentials *credentials.Credentials
	api         destinationAPI
	envLabel    string

	stdin        io.Reader
	stdinIsTTY   bool
	stdinTimeout time.Duration
	lookupEnv    func(string) (string, bool)

	promptSecret func(title string, validate func(string) error) (string, error)
	selectSite   func() (string, error)
	confirm      func(title string) (bool, error)
}

func NewHandler(ctx *runtime.Context, stdin io.Reader) *Handler {
	gql := graphqlclient.New(ctx.Credentials, ctx.EnvironmentSet, ctx.Logger)
	h := newBaseHandler(ctx, stdin)
	h.api = exportdestinationclient.New(gql, ctx.Logger)
	if ctx.EnvironmentSet != nil {
		h.envLabel = ctx.EnvironmentSet.EnvLabel()
	}
	return h
}

func NewHandlerWithClient(ctx *runtime.Context, api destinationAPI, stdin io.Reader) *Handler {
	h := newBaseHandler(ctx, stdin)
	h.api = api
	return h
}

func newBaseHandler(ctx *runtime.Context, stdin io.Reader) *Handler {
	return &Handler{
		credentials:  ctx.Credentials,
		stdin:        stdin,
		stdinTimeout: stdinKeyTimeout,
		stdinIsTTY:   term.IsTerminal(int(os.Stdin.Fd())), // #nosec G115 -- stdin fd is always 0
		lookupEnv:    os.LookupEnv,
		promptSecret: func(title string, validate func(string) error) (string, error) {
			return ui.SecretInput(title, ui.WithValidate(validate))
		},
		selectSite: func() (string, error) {
			opts := make([]ui.SelectOption[string], 0, len(exportdestinationclient.Sites))
			for _, s := range exportdestinationclient.Sites {
				opts = append(opts, ui.SelectOption[string]{Label: s, Value: s})
			}
			return ui.Select("Datadog site", opts)
		},
		confirm: func(title string) (bool, error) { return ui.Confirm(title) },
	}
}

func (h *Handler) requireAdminLogin() error {
	if h.credentials == nil {
		return fmt.Errorf("credentials not available — run `cre login` and retry")
	}
	if h.credentials.AuthType == credentials.AuthTypeApiKey {
		ui.ErrorWithSuggestions("API keys can't manage export destinations", []string{
			"Unset CRE_API_KEY and run 'cre login' as an organization admin",
		})
		return errors.New("export destinations can't be managed with an API key")
	}
	return nil
}

func friendlyError(err error) error {
	switch {
	case errors.Is(err, exportdestinationclient.ErrNotFound):
		return errors.New("no Datadog destination is configured; run `cre exporter datadog set` first")
	case errors.Is(err, exportdestinationclient.ErrUnauthenticated):
		return errors.New("your session is missing or has expired; run `cre login` and retry")
	case errors.Is(err, exportdestinationclient.ErrForbidden):
		return errors.New("permission denied: managing export destinations requires an organization admin signed in with `cre login`")
	}
	return err
}

func nonInteractive(ctx *runtime.Context) bool {
	return ctx.Viper != nil && ctx.Viper.GetBool(settings.Flags.NonInteractive.Name)
}

func addOutputFlags(cmd *cobra.Command, outputFormat *string, jsonFlag *bool) {
	cmd.Flags().StringVar(outputFormat, "output", "", `Output format: "json" prints the destination as JSON to stdout`)
	cmd.Flags().BoolVar(jsonFlag, "json", false, "Output as JSON (shorthand for --output=json)")
}

func formatTime(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return t.UTC().Format("2006-01-02 15:04:05 UTC")
}

func (h *Handler) printDestination(d *exportdestinationclient.Destination, outputFormat, headline string) error {
	if outputFormat == workflowresolve.OutputFormatJSON {
		data, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}

	state := "Disabled"
	if d.Enabled {
		state = "Enabled"
	}
	ui.Line()
	if headline != "" {
		ui.Success(headline)
	} else {
		ui.Title("Datadog export destination")
	}
	if h.envLabel != "" {
		ui.EnvContext(h.envLabel)
	}
	ui.Box(strings.Join([]string{
		fmt.Sprintf("Site:          %s", d.Site),
		fmt.Sprintf("Export:        %s", state),
		fmt.Sprintf("API key set:   %s (value is never shown)", formatTime(d.APIKeyUpdatedAt)),
		fmt.Sprintf("Created:       %s", formatTime(d.CreatedAt)),
		fmt.Sprintf("Updated:       %s", formatTime(d.UpdatedAt)),
	}, "\n"))
	ui.Line()
	return nil
}
