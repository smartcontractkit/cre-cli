package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	cmdcommon "github.com/smartcontractkit/cre-cli/cmd/common"
	"github.com/smartcontractkit/cre-cli/internal/constants"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/settings"
	"github.com/smartcontractkit/cre-cli/internal/ui"
)

var defaultOutputName = "binary.wasm"

func New(runtimeContext *runtime.Context) *cobra.Command {
	buildCmd := &cobra.Command{
		Use:     "build <workflow-folder-path>",
		Short:   "Compiles a workflow to a WASM binary",
		Long:    `Compiles the workflow to WASM and writes the raw binary to a file. Does not upload, register, or simulate.`,
		Args:    cobra.ExactArgs(1),
		Example: `cre workflow build ./my-workflow`,
		RunE: func(cmd *cobra.Command, args []string) error {
			outputPath, _ := cmd.Flags().GetString("output")
			skipTypeChecks, _ := cmd.Flags().GetBool(cmdcommon.SkipTypeChecksCLIFlag)
			noMinify, _ := cmd.Flags().GetBool(cmdcommon.NoMinifyCLIFlag)
			return execute(cmd.Context(), args[0], outputPath, skipTypeChecks, noMinify)
		},
	}
	buildCmd.Flags().StringP("output", "o", "", "Output file path for the compiled WASM binary (default: <workflow-folder>/binary.wasm)")
	buildCmd.Flags().Bool(cmdcommon.SkipTypeChecksCLIFlag, false, "Skip TypeScript project typecheck during compilation (passes "+cmdcommon.SkipTypeChecksFlag+" to cre-compile)")
	buildCmd.Flags().Bool(cmdcommon.NoMinifyCLIFlag, false, "Disable JS minification for TypeScript workflow builds (passes "+cmdcommon.NoMinifyFlag+" to cre-compile)")
	return buildCmd
}

func execute(ctx context.Context, workflowFolder, outputPath string, skipTypeChecks bool, noMinify bool) error {
	workflowDir, err := filepath.Abs(workflowFolder)
	if err != nil {
		return fmt.Errorf("resolve workflow folder: %w", err)
	}

	workflowYAML := filepath.Join(workflowDir, constants.DefaultWorkflowSettingsFileName)
	pathFromYAML, err := settings.GetWorkflowPathFromFile(workflowYAML)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("workflow folder does not contain %s: %w", constants.DefaultWorkflowSettingsFileName, err)
		}
		return fmt.Errorf("read workflow settings: %w", err)
	}

	resolvedPath, err := cmdcommon.ResolveWorkflowPath(workflowDir, pathFromYAML)
	if err != nil {
		return fmt.Errorf("resolve workflow path: %w", err)
	}

	if outputPath == "" {
		outputPath = filepath.Join(workflowDir, defaultOutputName)
	}
	outputPath = cmdcommon.EnsureWasmExtension(outputPath)

	ui.Dim("Compiling workflow...")
	wasmBytes, err := cmdcommon.CompileWorkflowToWasm(ctx, resolvedPath, cmdcommon.WorkflowCompileOptions{
		StripSymbols:   true,
		SkipTypeChecks: skipTypeChecks,
		NoMinify:       noMinify,
		AllowScripts:   true, // builds the user's own project
	})
	if err != nil {
		ui.Error("Build failed:")
		return fmt.Errorf("failed to compile workflow: %w", err)
	}
	ui.Success("Workflow compiled successfully")
	ui.Dim(fmt.Sprintf("Binary hash: %s", cmdcommon.HashBytes(wasmBytes)))

	if err := os.WriteFile(outputPath, wasmBytes, 0666); err != nil { //nolint:gosec
		return fmt.Errorf("failed to write WASM binary: %w", err)
	}

	ui.Success(fmt.Sprintf("Build output written to %s", outputPath))
	return nil
}
