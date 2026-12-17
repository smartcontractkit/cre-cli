package verify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	cmdcommon "github.com/smartcontractkit/cre-cli/cmd/common"
	"github.com/smartcontractkit/cre-cli/cmd/workflow/hash"
	"github.com/smartcontractkit/cre-cli/internal/client/graphqlclient"
	"github.com/smartcontractkit/cre-cli/internal/client/workflowdataclient"
	"github.com/smartcontractkit/cre-cli/internal/constants"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/ui"
	"github.com/smartcontractkit/cre-cli/internal/workflowresolve"
)

// ErrMismatch is returned when the locally built hash differs from the deployed one.
var ErrMismatch = errors.New("workflow hash does not match the deployed workflow")

// Inputs holds resolved flag values for workflow verify.
type Inputs struct {
	WorkflowIDOrHash string
	WorkflowPath     string // workflow main file path from workflow.yaml
	ConfigPath       string
	SkipTypeChecks   bool
	NoMinify         bool
	AllowScripts     bool
	// WorkDir is the workflow folder to build. The CLI has already changed into the folder given
	// on the command line before Run is called, so the default (the current directory) is that
	// folder; the check, the install and the build all use this one directory.
	WorkDir string
}

// Deployed is the deployed workflow record verify compares against.
type Deployed struct {
	WorkflowID   string
	Name         string
	OwnerAddress string
}

// Result is the outcome of a verification.
type Result struct {
	Commit   string
	Dirty    bool
	Deployed string
	Built    string
	Match    bool
}

// Lookup fetches the deployed workflows.
type Lookup interface {
	ListAll(ctx context.Context, pageSize int) ([]workflowdataclient.Workflow, error)
}

// Run verifies that the workflow source in WorkDir builds to the deployed workflow hash.
func Run(ctx context.Context, lookup Lookup, in Inputs) (*Result, error) {
	id := strings.TrimPrefix(strings.TrimSpace(in.WorkflowIDOrHash), "0x")
	if !workflowresolve.LooksLikeWorkflowID(id) {
		return nil, fmt.Errorf("%q is not a workflow ID: expected a 64-character hex hash", in.WorkflowIDOrHash)
	}

	// Refuse before doing anything else, so a hostile repo never gets a chance to run.
	workDir := in.WorkDir
	if workDir == "" {
		var err error
		if workDir, err = os.Getwd(); err != nil {
			return nil, fmt.Errorf("workflow directory: %w", err)
		}
	}
	mainFile, err := cmdcommon.ResolveWorkflowPath(workDir, in.WorkflowPath)
	if err != nil {
		return nil, fmt.Errorf("workflow path: %w", err)
	}
	root, main, err := cmdcommon.WorkflowPathRootAndMain(mainFile)
	if err != nil {
		return nil, err
	}
	language := cmdcommon.GetWorkflowLanguage(main)
	if !in.AllowScripts {
		if err := cmdcommon.CheckBuildScripts(root, language); err != nil {
			return nil, err
		}
	}

	deployed, err := fetchDeployed(ctx, lookup, id)
	if err != nil {
		return nil, err
	}

	if language == constants.WorkflowLanguageTypeScript {
		spinner := ui.NewSpinner()
		spinner.Start("Installing dependencies...")
		err := cmdcommon.InstallTSDependencies(ctx, root, in.AllowScripts)
		spinner.Stop()
		if err != nil {
			return nil, fmt.Errorf("%w\n(some packages need install scripts to build; see docs/guides/verification.md. If you have read them, pass --%s in a disposable container)", err, cmdcommon.AllowScriptsCLIFlag)
		}
	}

	hashes, err := hash.Compute(ctx, hash.Inputs{
		ForUser:        deployed.OwnerAddress,
		ConfigPath:     in.ConfigPath,
		WorkflowName:   deployed.Name,
		WorkflowPath:   in.WorkflowPath,
		WorkflowDir:    workDir,
		SkipTypeChecks: in.SkipTypeChecks,
		NoMinify:       in.NoMinify,
		AllowScripts:   in.AllowScripts,
	})
	if err != nil {
		return nil, err
	}

	commit, dirty := gitState(ctx, root)
	return &Result{
		Commit:   commit,
		Dirty:    dirty,
		Deployed: deployed.WorkflowID,
		Built:    hashes.Workflow,
		Match:    sameHash(deployed.WorkflowID, hashes.Workflow),
	}, nil
}

// sameHash compares workflow IDs regardless of case and 0x prefix: the platform and the CLI do
// not agree on the encoding.
func sameHash(a, b string) bool {
	trim := func(s string) string { return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "0x") }
	return trim(a) == trim(b)
}

func fetchDeployed(ctx context.Context, lookup Lookup, id string) (*Deployed, error) {
	spinner := ui.NewSpinner()
	spinner.Start("Fetching deployed workflow hash...")
	rows, err := lookup.ListAll(ctx, workflowdataclient.DefaultPageSize)
	spinner.Stop()
	if err != nil {
		return nil, fmt.Errorf("fetching deployed workflow: %w", err)
	}
	for _, r := range rows {
		if strings.EqualFold(strings.TrimPrefix(r.WorkflowID, "0x"), id) {
			return &Deployed{WorkflowID: r.WorkflowID, Name: r.Name, OwnerAddress: r.OwnerAddress}, nil
		}
	}
	return nil, fmt.Errorf("no deployed workflow found with ID %q", id)
}

func gitState(ctx context.Context, dir string) (commit string, dirty bool) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return "unknown (not a git checkout)", false
	}
	commit = strings.TrimSpace(string(out))
	st, err := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain").Output()
	return commit, err == nil && len(strings.TrimSpace(string(st))) > 0
}

// New returns the cobra command.
func New(runtimeContext *runtime.Context) *cobra.Command {
	var allowScripts bool
	var workflowID string

	cmd := &cobra.Command{
		Use:   "verify <workflow-folder-path>",
		Short: "Verifies that a workflow folder builds to the deployed workflow hash",
		Long: `Fetches the deployed workflow hash for --workflow-id, builds the workflow in the folder, ` +
			`compares the hashes and prints the commit it built.

Building runs repository-controlled code, so by default verify refuses to run a ` + "`make build`" + `
or package lifecycle scripts (preinstall, postinstall, prepare, trustedDependencies). TypeScript
dependencies are installed with ` + "`bun install --ignore-scripts`" + `. Pass --allow-scripts only for
code you have read, ideally in a disposable container with no credentials (see docs/guides/verification.md).`,
		Example: `  cre workflow verify ./my-workflow --workflow-id 00ab...ef
  cre workflow verify ./my-workflow --workflow-id 00ab...ef --allow-scripts`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, v := runtimeContext.Settings, runtimeContext.Viper
			if s == nil {
				return errors.New("workflow settings not loaded; ensure workflow.yaml is valid")
			}
			if runtimeContext.Credentials == nil {
				return errors.New("credentials not available — run `cre login` and retry")
			}
			gql := graphqlclient.New(runtimeContext.Credentials, runtimeContext.EnvironmentSet, runtimeContext.Logger)
			wdc := workflowdataclient.New(gql, runtimeContext.Logger)

			res, err := Run(cmd.Context(), wdc, Inputs{
				WorkflowIDOrHash: workflowID,
				WorkflowPath:     s.Workflow.WorkflowArtifactSettings.WorkflowPath,
				ConfigPath:       cmdcommon.ResolveConfigPath(v, s.Workflow.WorkflowArtifactSettings.ConfigPath),
				SkipTypeChecks:   v.GetBool(cmdcommon.SkipTypeChecksCLIFlag),
				NoMinify:         v.GetBool(cmdcommon.NoMinifyCLIFlag),
				AllowScripts:     allowScripts,
			})
			if err != nil {
				return err
			}
			return report(res)
		},
	}

	cmd.Flags().StringVar(&workflowID, "workflow-id", "", "Deployed workflow ID (64-character hex hash) to verify against")
	_ = cmd.MarkFlagRequired("workflow-id")
	cmd.Flags().BoolVar(&allowScripts, cmdcommon.AllowScriptsCLIFlag, false,
		"Allow the build to run make build and package scripts (only for code you have read, ideally in a disposable container)")
	cmd.Flags().Bool(cmdcommon.SkipTypeChecksCLIFlag, false, "Skip TypeScript project typecheck during compilation")
	cmd.Flags().Bool(cmdcommon.NoMinifyCLIFlag, false, "Disable JS minification for TypeScript workflow builds")
	cmd.Flags().String("config", "", "Override the config file path from workflow.yaml")
	return cmd
}

func report(res *Result) error {
	commit := res.Commit
	if res.Dirty {
		commit += " (with uncommitted changes)"
	}
	ui.Dim(fmt.Sprintf("Commit built:  %s", commit))
	ui.Dim(fmt.Sprintf("Deployed hash: %s", res.Deployed))
	ui.Dim(fmt.Sprintf("Built hash:    %s", res.Built))
	if !res.Match {
		return ErrMismatch
	}
	ui.Success("Verified: the built workflow matches the deployed workflow")
	return nil
}
