package datadog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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

// envProbeTimeout bounds the wait for stdin when the env var already supplies a key, so an
// idle inherited stdin (CI) doesn't stall; piped input normally arrives well within it.
const envProbeTimeout = 2 * time.Second

// keyFromEnvOrStdin returns the key and where it came from. A piped key wins over the
// env var; if both are present and differ it fails rather than guess.
func (h *Handler) keyFromEnvOrStdin() (key exportdestinationclient.APIKey, source string, err error) {
	var envKey exportdestinationclient.APIKey
	haveEnv := false
	if v, ok := h.lookupEnv(APIKeyEnvVar); ok && strings.TrimSpace(v) != "" {
		envKey, err = exportdestinationclient.NewAPIKey(v)
		if err != nil {
			return envKey, "", fmt.Errorf("%s: %w", APIKeyEnvVar, err)
		}
		haveEnv = true
	}

	var stdinKey exportdestinationclient.APIKey
	haveStdin := false
	if !h.stdinIsTTY && h.stdin != nil {
		wait := h.stdinTimeout
		if haveEnv && envProbeTimeout < wait {
			wait = envProbeTimeout
		}
		raw, timedOut, rerr := h.readStdin(wait)
		switch {
		case rerr != nil:
			return key, "", fmt.Errorf("read API key from stdin: %w", rerr)
		case timedOut && !haveEnv:
			return key, "", fmt.Errorf("timed out after %s waiting for the API key on stdin; set %s or pipe the key in", wait, APIKeyEnvVar)
		case !timedOut && strings.TrimSpace(raw) != "":
			stdinKey, err = exportdestinationclient.NewAPIKey(raw)
			if err != nil {
				return stdinKey, "", fmt.Errorf("stdin: %w", err)
			}
			haveStdin = true
		}
	}

	switch {
	case haveStdin && haveEnv && stdinKey.Reveal() != envKey.Reveal():
		return key, "", fmt.Errorf("%s and piped stdin hold different API keys; unset the variable or stop piping", APIKeyEnvVar)
	case haveStdin:
		return stdinKey, "stdin", nil
	case haveEnv:
		return envKey, APIKeyEnvVar, nil
	}
	return key, "", nil
}

func (h *Handler) readStdin(wait time.Duration) (data string, timedOut bool, err error) {
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		d, e := io.ReadAll(io.LimitReader(h.stdin, maxKeyInputBytes))
		ch <- result{d, e}
	}()
	select {
	case r := <-ch:
		return string(r.data), false, r.err
	case <-time.After(wait):
		return "", true, nil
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

	key, keySource, err := h.keyFromEnvOrStdin()
	haveKey := keySource != ""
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

	if haveKey && in.OutputFormat != workflowresolve.OutputFormatJSON {
		fmt.Fprintln(os.Stderr, ui.RenderDim("Using the API key from "+keySource))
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

The key is read from piped stdin, ` + APIKeyEnvVar + `, or a hidden prompt.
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
