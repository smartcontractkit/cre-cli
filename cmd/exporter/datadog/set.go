package datadog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/smartcontractkit/cre-cli/internal/client/exportdestinationclient"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/settings"
	"github.com/smartcontractkit/cre-cli/internal/ui"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

type SetInputs struct {
	Site           string
	Enable         bool
	EnableSet      bool
	Yes            bool
	NonInteractive bool
	OutputFormat   string
}

// stdinKeyTimeout is long because a secret manager may wait for a passphrase before writing the key.
const stdinKeyTimeout = 2 * time.Minute

func (h *Handler) keyFromEnvOrStdin() (key exportdestinationclient.APIKey, found bool, err error) {
	if v, ok := h.lookupEnv(APIKeyEnvVar); ok && strings.TrimSpace(v) != "" {
		key, err := exportdestinationclient.NewAPIKey(v)
		if err != nil {
			return key, true, fmt.Errorf("%s: %w", APIKeyEnvVar, err)
		}
		return key, true, nil
	}

	if h.stdinIsTTY || h.stdin == nil {
		return exportdestinationclient.APIKey{}, false, nil
	}

	type readResult struct {
		data []byte
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(h.stdin, maxKeyInputBytes))
		ch <- readResult{data, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return exportdestinationclient.APIKey{}, false, fmt.Errorf("read API key from stdin: %w", r.err)
		}
		if strings.TrimSpace(string(r.data)) == "" {
			return exportdestinationclient.APIKey{}, false, nil
		}
		key, err := exportdestinationclient.NewAPIKey(string(r.data))
		if err != nil {
			return key, true, fmt.Errorf("stdin: %w", err)
		}
		return key, true, nil
	case <-time.After(h.stdinTimeout):
		return exportdestinationclient.APIKey{}, false, fmt.Errorf("timed out after %s waiting for the API key on stdin; set %s or pipe the key in", h.stdinTimeout, APIKeyEnvVar)
	}
}

func (h *Handler) promptAPIKey() (exportdestinationclient.APIKey, error) {
	validate := func(s string) error {
		_, err := exportdestinationclient.NewAPIKey(s)
		return err
	}
	raw, err := h.promptSecret("Datadog API key (input is hidden)", validate)
	if err != nil {
		return exportdestinationclient.APIKey{}, err
	}
	return exportdestinationclient.NewAPIKey(raw)
}

func (h *Handler) ExecuteSet(ctx context.Context, in SetInputs) error {
	if err := h.requireAdminLogin(); err != nil {
		return err
	}

	interactive := !in.NonInteractive && h.stdinIsTTY

	site := ""
	if in.Site != "" {
		s, err := exportdestinationclient.NormalizeSite(in.Site)
		if err != nil {
			return fmt.Errorf("--site: %w", err)
		}
		site = s
	}

	key, haveKey, err := h.keyFromEnvOrStdin()
	if err != nil {
		return err
	}
	if !haveKey && !interactive {
		why := "stdin is not a terminal"
		if in.NonInteractive {
			why = "--non-interactive is set"
		}
		ui.ErrorWithSuggestions("No Datadog API key provided", []string{
			"Set " + APIKeyEnvVar + ", or",
			"Pipe the key to stdin, e.g. `pass datadog/api-key | cre exporter datadog set --site us1`",
			"The hidden key prompt is off because " + why + "; run in an interactive terminal to use it",
		})
		return errors.New("no Datadog API key provided (the hidden prompt is unavailable because " + why + ")")
	}

	spinner := ui.NewSpinner()
	spinner.Start("Checking existing Datadog destination...")
	existing, err := h.api.Get(ctx)
	spinner.Stop()
	if err != nil {
		return friendlyError(err)
	}

	switch {
	case existing != nil && site == "":
		site = existing.Site
	case existing != nil && site != existing.Site:
		return fmt.Errorf("the destination's site can't be changed (it is %q, not %q)", existing.Site, site)
	case existing == nil && site == "":
		if !interactive {
			ui.ErrorWithSuggestions("No Datadog site given", []string{"Pass --site, one of: " + strings.Join(exportdestinationclient.Sites, ", ")})
			return errors.New("--site is required when creating a destination")
		}
		s, err := h.selectSite()
		if err != nil {
			return err
		}
		site = s
	}

	if existing != nil && !in.Yes {
		if !interactive {
			ui.ErrorWithSuggestions("Non-interactive mode requires all inputs via flags", []string{"--yes"})
			return errors.New("replacing the API key needs confirmation; pass --yes")
		}
		ok, err := h.confirm("Replace the stored Datadog API key?")
		if err != nil {
			return err
		}
		if !ok {
			return ErrCancelled
		}
	}

	if !haveKey {
		key, err = h.promptAPIKey()
		if err != nil {
			return err
		}
	}

	var enabled *bool
	switch {
	case in.EnableSet:
		v := in.Enable
		enabled = &v
	case existing == nil && interactive:
		ok, err := h.confirm("Enable export now?")
		if err != nil {
			return err
		}
		enabled = &ok
	}

	spinner.Start("Saving Datadog destination...")
	d, err := h.api.Upsert(ctx, exportdestinationclient.UpsertInput{Site: site, APIKey: &key, Enabled: enabled})
	spinner.Stop()
	if err != nil {
		return friendlyError(err)
	}

	headline := "Datadog destination saved"
	if existing != nil {
		headline = "Datadog API key replaced"
	}
	return h.printDestination(d, in.OutputFormat, headline)
}

func newSetCmd(runtimeContext *runtime.Context) *cobra.Command {
	var site string
	var enable bool
	var outputFormat string
	var jsonFlag bool

	cmd := &cobra.Command{
		Use:   "set",
		Short: "Create the Datadog destination or replace its API key",
		Long: `Create the Datadog export destination, or replace its API key.

The key is read from ` + APIKeyEnvVar + `, piped stdin, or a hidden prompt.
New destinations start with export off; pass --enable to turn it on.
The site can't be changed after creation.`,
		Example: "cre exporter datadog set --site us1\n" +
			"  " + APIKeyEnvVar + "=... cre exporter datadog set --site eu1 --enable\n" +
			"  pass datadog/api-key | cre exporter datadog set --site us1 --yes",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := workflowresolve.ResolveOutputFormat(outputFormat, jsonFlag)
			if err != nil {
				return err
			}
			yes, err := cmd.Flags().GetBool(settings.Flags.SkipConfirmation.Name)
			if err != nil {
				return err
			}
			return NewHandler(runtimeContext, cmd.InOrStdin()).ExecuteSet(cmd.Context(), SetInputs{
				Site:           site,
				Enable:         enable,
				EnableSet:      cmd.Flags().Changed("enable"),
				Yes:            yes,
				NonInteractive: nonInteractive(runtimeContext),
				OutputFormat:   format,
			})
		},
	}

	cmd.Flags().StringVar(&site, "site", "", "Datadog site: "+strings.Join(exportdestinationclient.Sites, ", ")+" (required when creating)")
	cmd.Flags().BoolVar(&enable, "enable", false, "Turn export on (--enable=false turns it off)")
	settings.AddSkipConfirmation(cmd)
	addOutputFlags(cmd, &outputFormat, &jsonFlag)
	return cmd
}
