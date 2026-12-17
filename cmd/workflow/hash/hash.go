package hash

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	workflowUtils "github.com/smartcontractkit/chainlink-common/pkg/workflows"

	cmdcommon "github.com/smartcontractkit/cre-cli/cmd/common"
	"github.com/smartcontractkit/cre-cli/internal/ethkeys"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/settings"
	"github.com/smartcontractkit/cre-cli/internal/ui"
)

type Inputs struct {
	ForUser      string
	WasmPath     string
	ConfigPath   string
	WorkflowName string
	WorkflowPath string
	// WorkflowDir is the folder WorkflowPath is relative to. Empty means the current directory.
	WorkflowDir       string
	OwnerFromSettings string
	PrivateKey        string // #nosec G117 -- CLI flag for optional signing key input
	SkipTypeChecks    bool
	NoMinify          bool
	// AllowScripts lets the build run Makefiles and package scripts. False refuses them.
	AllowScripts bool
	RegistryType settings.RegistryType
	DerivedOwner string
}

func New(runtimeContext *runtime.Context) *cobra.Command {
	hashCmd := &cobra.Command{
		Use:   "hash <workflow-folder-path>",
		Short: "Computes and displays workflow hashes",
		Long:  `Computes the binary hash, config hash, and workflow hash for a workflow. The workflow hash uses the same algorithm as the on-chain workflow ID.`,
		Args:  cobra.ExactArgs(1),
		Example: `  cre workflow hash ./my-workflow
  cre workflow hash ./my-workflow --public_key 0x1234...abcd`,
		RunE: func(cmd *cobra.Command, args []string) error {
			forUser, _ := cmd.Flags().GetString("public_key")

			s := runtimeContext.Settings
			v := runtimeContext.Viper

			registryType, err := resolveRegistryType(runtimeContext)
			if err != nil {
				return err
			}

			inputs := Inputs{
				ForUser:           forUser,
				WasmPath:          v.GetString("wasm"),
				ConfigPath:        cmdcommon.ResolveConfigPath(v, s.Workflow.WorkflowArtifactSettings.ConfigPath),
				WorkflowName:      s.Workflow.UserWorkflowSettings.WorkflowName,
				WorkflowPath:      s.Workflow.WorkflowArtifactSettings.WorkflowPath,
				OwnerFromSettings: s.Workflow.UserWorkflowSettings.WorkflowOwnerAddress,
				PrivateKey:        s.User.PrivateKey(settings.EVM),
				SkipTypeChecks:    v.GetBool(cmdcommon.SkipTypeChecksCLIFlag),
				NoMinify:          v.GetBool(cmdcommon.NoMinifyCLIFlag),
				AllowScripts:      true, // `hash` builds the user's own project
				RegistryType:      registryType,
				DerivedOwner:      runtimeContext.DerivedWorkflowOwner,
			}

			return Execute(cmd.Context(), inputs)
		},
	}

	hashCmd.Flags().String("public_key", "",
		"Owner address to use for computing the workflow hash. "+
			"Required when the owner cannot be automatically derived. "+
			"Auto-derivation uses workflow-owner-address/CRE_ETH_PRIVATE_KEY for on-chain or login-derived owner for off-chain. "+
			"If provided, overrides the owner derived from credentials or settings.")
	hashCmd.Flags().String("wasm", "", "Path or URL to a pre-built WASM binary (skips compilation)")
	hashCmd.Flags().String("config", "", "Override the config file path from workflow.yaml")
	hashCmd.Flags().Bool("no-config", false, "Hash without a config file")
	hashCmd.Flags().Bool("default-config", false, "Use the config path from workflow.yaml settings (default behavior)")
	hashCmd.MarkFlagsMutuallyExclusive("config", "no-config", "default-config")
	hashCmd.Flags().Bool(cmdcommon.SkipTypeChecksCLIFlag, false, "Skip TypeScript project typecheck during compilation (passes "+cmdcommon.SkipTypeChecksFlag+" to cre-compile)")
	hashCmd.Flags().Bool(cmdcommon.NoMinifyCLIFlag, false, "Disable JS minification for TypeScript workflow builds (passes "+cmdcommon.NoMinifyFlag+" to cre-compile)")

	return hashCmd
}

// Hashes holds the values computed by Compute.
type Hashes struct {
	Binary   string
	Config   string
	Workflow string
}

// Execute computes the hashes and prints them.
func Execute(ctx context.Context, inputs Inputs) error {
	h, err := Compute(ctx, inputs)
	if err != nil {
		return err
	}

	ui.Dim(fmt.Sprintf("Binary hash:   %s", h.Binary))
	ui.Dim(fmt.Sprintf("Config hash:   %s", h.Config))
	ui.Dim(fmt.Sprintf("Workflow hash: %s", h.Workflow))

	return nil
}

// Compute builds the workflow and returns its binary, config and workflow hashes.
func Compute(ctx context.Context, inputs Inputs) (*Hashes, error) {
	rawBinary, err := loadBinary(ctx, inputs.WasmPath, inputs.WorkflowDir, inputs.WorkflowPath, inputs.SkipTypeChecks, inputs.NoMinify, inputs.AllowScripts)
	if err != nil {
		return nil, err
	}

	binary, err := cmdcommon.CompressBrotli(rawBinary)
	if err != nil {
		return nil, fmt.Errorf("failed to compress binary: %w", err)
	}

	config, err := loadConfig(ctx, inputs.ConfigPath)
	if err != nil {
		return nil, err
	}

	ownerAddress, err := ResolveOwnerForRegistry(
		inputs.RegistryType,
		inputs.ForUser,
		inputs.OwnerFromSettings,
		inputs.PrivateKey,
		inputs.DerivedOwner,
	)
	if err != nil {
		return nil, err
	}

	binaryHash := cmdcommon.HashBytes(binary)
	configHash := cmdcommon.HashBytes(config)

	workflowID, err := workflowUtils.GenerateWorkflowIDFromStrings(ownerAddress, inputs.WorkflowName, binary, config, "")
	if err != nil {
		return nil, fmt.Errorf("failed to generate workflow hash: %w", err)
	}

	return &Hashes{Binary: binaryHash, Config: configHash, Workflow: workflowID}, nil
}

func ResolveOwner(forUser, ownerFromSettings, privateKey string) (string, error) {
	if forUser != "" {
		return forUser, nil
	}

	if ownerFromSettings != "" {
		return ownerFromSettings, nil
	}

	if privateKey != "" {
		addr, err := ethkeys.DeriveEthAddressFromPrivateKey(privateKey)
		if err != nil {
			return "", fmt.Errorf("failed to derive owner from private key: %w", err)
		}
		return addr, nil
	}

	return "", fmt.Errorf("cannot determine workflow owner: provide --public_key or ensure CRE_ETH_PRIVATE_KEY is set")
}

func ResolveOwnerForRegistry(registryType settings.RegistryType, forUser, ownerFromSettings, privateKey, derivedOwner string) (string, error) {
	if registryType == settings.RegistryTypeOffChain {
		if forUser != "" {
			return forUser, nil
		}
		if derivedOwner == "" {
			return "", fmt.Errorf("cannot determine workflow owner for off-chain registry: provide --public_key")
		}
		return derivedOwner, nil
	}

	return ResolveOwner(forUser, ownerFromSettings, privateKey)
}

func resolveRegistryType(runtimeContext *runtime.Context) (settings.RegistryType, error) {
	if runtimeContext.ResolvedRegistry != nil {
		return runtimeContext.ResolvedRegistry.Type(), nil
	}

	deploymentRegistry := runtimeContext.Settings.Workflow.UserWorkflowSettings.DeploymentRegistry
	if deploymentRegistry == "" {
		return settings.RegistryTypeOnChain, nil
	}

	if runtimeContext.TenantContext != nil {
		resolved, err := settings.ResolveRegistry(
			deploymentRegistry,
			runtimeContext.TenantContext,
			runtimeContext.EnvironmentSet,
		)
		if err != nil {
			return "", err
		}
		return resolved.Type(), nil
	}

	if isPrivateRegistryID(deploymentRegistry) {
		return settings.RegistryTypeOffChain, nil
	}

	return settings.RegistryTypeOnChain, nil
}

func isPrivateRegistryID(deploymentRegistry string) bool {
	return strings.EqualFold(deploymentRegistry, "private")
}

func loadBinary(ctx context.Context, wasmFlag, workflowDir, workflowPathFromSettings string, skipTypeChecks bool, noMinify bool, allowScripts bool) ([]byte, error) {
	if wasmFlag != "" {
		if cmdcommon.IsURL(wasmFlag) {
			ui.Dim("Fetching WASM binary from URL...")
			data, err := cmdcommon.FetchURL(ctx, wasmFlag)
			if err != nil {
				return nil, fmt.Errorf("failed to fetch WASM from URL: %w", err)
			}
			ui.Success("Fetched WASM binary from URL")
			return cmdcommon.EnsureRawWasm(data)
		}
		ui.Dim("Reading pre-built WASM binary...")
		data, err := os.ReadFile(wasmFlag)
		if err != nil {
			return nil, fmt.Errorf("failed to read WASM binary: %w", err)
		}
		ui.Success(fmt.Sprintf("Loaded WASM binary from %s", wasmFlag))
		return cmdcommon.EnsureRawWasm(data)
	}

	if workflowDir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("workflow directory: %w", err)
		}
		workflowDir = cwd
	}
	resolvedWorkflowPath, err := cmdcommon.ResolveWorkflowPath(workflowDir, workflowPathFromSettings)
	if err != nil {
		return nil, fmt.Errorf("workflow path: %w", err)
	}

	spinner := ui.NewSpinner()
	spinner.Start("Compiling workflow...")
	wasmBytes, err := cmdcommon.CompileWorkflowToWasm(ctx, resolvedWorkflowPath, cmdcommon.WorkflowCompileOptions{
		StripSymbols:   true,
		SkipTypeChecks: skipTypeChecks,
		NoMinify:       noMinify,
		AllowScripts:   allowScripts,
	})
	spinner.Stop()
	if err != nil {
		ui.Error("Build failed:")
		return nil, fmt.Errorf("failed to compile workflow: %w", err)
	}
	ui.Success("Workflow compiled")

	return wasmBytes, nil
}

func loadConfig(ctx context.Context, configPath string) ([]byte, error) {
	if configPath == "" {
		return nil, nil
	}
	if cmdcommon.IsURL(configPath) {
		ui.Dim("Fetching config from URL...")
		data, err := cmdcommon.FetchURL(ctx, configPath)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch config from URL: %w", err)
		}
		return data, nil
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}
	return data, nil
}
