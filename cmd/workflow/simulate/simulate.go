package simulate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.uber.org/zap/zapcore"

	"github.com/smartcontractkit/chainlink-common/pkg/beholder"
	capreg "github.com/smartcontractkit/chainlink-common/pkg/capabilities/registry"
	httptypedapi "github.com/smartcontractkit/chainlink-common/pkg/capabilities/v2/triggers/http"
	"github.com/smartcontractkit/chainlink-common/pkg/logger"
	"github.com/smartcontractkit/chainlink-common/pkg/services"
	commonsettings "github.com/smartcontractkit/chainlink-common/pkg/settings"
	"github.com/smartcontractkit/chainlink-common/pkg/settings/cresettings"
	pb "github.com/smartcontractkit/chainlink-protos/cre/go/sdk"
	"github.com/smartcontractkit/chainlink-protos/cre/go/values"
	simulator "github.com/smartcontractkit/chainlink/v2/core/services/workflows/cmd/cre/utils"
	v2 "github.com/smartcontractkit/chainlink/v2/core/services/workflows/v2"

	cmdcommon "github.com/smartcontractkit/cre-cli/cmd/common"
	"github.com/smartcontractkit/cre-cli/cmd/workflow/simulate/chain"
	_ "github.com/smartcontractkit/cre-cli/cmd/workflow/simulate/chain/evm"     // register EVM chain family via package init
	_ "github.com/smartcontractkit/cre-cli/cmd/workflow/simulate/chain/solana"  // register Solana chain family via package init
	_ "github.com/smartcontractkit/cre-cli/cmd/workflow/simulate/chain/stellar" // register Stellar chain family via package init
	"github.com/smartcontractkit/cre-cli/internal/constants"
	"github.com/smartcontractkit/cre-cli/internal/credentials"
	"github.com/smartcontractkit/cre-cli/internal/runtime"
	"github.com/smartcontractkit/cre-cli/internal/settings"
	"github.com/smartcontractkit/cre-cli/internal/ui"
	"github.com/smartcontractkit/cre-cli/internal/validation"
)

const WorkflowExecutionTimeout = 5 * time.Minute
const defaultHTTPTriggerServerPort = 2000

// executionMetadataWindowEnd is the end of the window that opens execution metadata in
// simulation. The engine's FeatureExecutionMetadataActivePeriod is a closed [lower, upper]
// time range, so it needs an upper bound: any date comfortably in the future works. This one
// is kept before 2100, which is where the engine's default "disabled" window starts.
var executionMetadataWindowEnd = time.Date(2099, 12, 31, 23, 59, 59, 0, time.UTC)

type Inputs struct {
	WasmPath     string `validate:"omitempty,file,ascii,max=97" cli:"--wasm"`
	WorkflowPath string `validate:"required,workflow_path_read"`
	ConfigPath   string `validate:"omitempty,file,ascii,max=97"`
	SecretsPath  string `validate:"omitempty,file,ascii,max=97"`
	EngineLogs   bool   `validate:"omitempty" cli:"--engine-logs"`
	Broadcast    bool   `validate:"-"`
	WorkflowName string `validate:"required,workflow_name"`
	// Chain-type-specific fields
	ChainTypeClients map[string]map[uint64]chain.ChainClient `validate:"omitempty"`
	ChainTypeKeys    map[string]interface{}                  `validate:"-"`
	// ChainTypeResolved holds the full ResolveClients bundle per chain type
	// (clients, forwarders, experimental-selector flags) so later steps
	// (health check, capability registration) have a single source of truth.
	ChainTypeResolved map[string]chain.ResolvedChains `validate:"-"`
	// Non-interactive mode options
	NonInteractive  bool `validate:"-"`
	HasTriggerIndex bool
	TriggerIndex    int               `validate:"-"`
	HTTPPayload     string            `validate:"-"` // JSON string or /path/to/file.json
	HTTPTriggerPort int               `validate:"min=1,max=65535"`
	ChainTypeInputs map[string]string `validate:"-"` // CLI-supplied chain-type-specific trigger inputs
	// Listen keeps the HTTP trigger server running after each execution so it can
	// process additional requests until the user interrupts (ctrl-C).
	Listen bool `validate:"-"`
	// Limits enforcement
	LimitsPath string `validate:"-"` // "default" or path to custom limits JSON
	// SkipTypeChecks passes --skip-type-checks to cre-compile for TypeScript workflows.
	SkipTypeChecks bool `validate:"-"`
	// NoMinify passes --no-minify to cre-compile for TypeScript workflows.
	NoMinify bool `validate:"-"`
	// InvocationDir is the working directory at the time the CLI was invoked, before
	// SetExecutionContext changes it to the workflow directory. Used to resolve file
	// paths entered interactively or via flags relative to where the user ran the command.
	InvocationDir string `validate:"-"`
	// WorkflowFolderName is the name of the workflow's directory (i.e. the argument
	// the user passes to `cre workflow simulate`). Unlike WorkflowName (the Workflow
	// Registry name from workflow.yaml, which can differ), this is what should be
	// used to render restart-command hints so they match what the user actually typed.
	WorkflowFolderName string `validate:"-"`
}

func New(runtimeContext *runtime.Context) *cobra.Command {
	var simulateCmd = &cobra.Command{
		Use:     "simulate <workflow-folder-path>",
		Short:   "Simulates a workflow",
		Long:    `This command simulates a workflow.`,
		Args:    cobra.ExactArgs(1),
		Example: `cre workflow simulate ./my-workflow`,
		RunE: func(cmd *cobra.Command, args []string) error {
			handler := newHandler(runtimeContext)

			inputs, err := handler.ResolveInputs(runtimeContext.Viper, runtimeContext.Settings)
			if err != nil {
				return err
			}
			err = handler.ValidateInputs(inputs)
			if err != nil {
				return err
			}
			return handler.Execute(cmd.Context(), inputs)
		},
	}

	simulateCmd.Flags().BoolP("engine-logs", "g", false, "Enable non-fatal engine logging")
	simulateCmd.Flags().Bool("broadcast", false, "Broadcast transactions to configured chains (default: false)")
	simulateCmd.Flags().String("wasm", "", "Path or URL to a pre-built WASM binary (skips compilation)")
	simulateCmd.Flags().String("config", "", "Override the config file path from workflow.yaml")
	simulateCmd.Flags().Bool("no-config", false, "Simulate without a config file")
	simulateCmd.Flags().Bool("default-config", false, "Use the config path from workflow.yaml settings (default behavior)")
	simulateCmd.MarkFlagsMutuallyExclusive("config", "no-config", "default-config")
	// Non-interactive trigger selection flags
	simulateCmd.Flags().Int("trigger-index", -1, "Index of the trigger to run (0-based)")
	simulateCmd.Flags().String("http-payload", "", "HTTP trigger payload as JSON string or path to JSON file")
	simulateCmd.Flags().Int("http-trigger-port", defaultHTTPTriggerServerPort, "Port used by the local HTTP trigger server")
	simulateCmd.Flags().Bool("listen", false, "Listen for HTTP requests, cron schedules or supported log triggers and run the simulator for each match")

	// Register chain-type-specific CLI flags (e.g., --evm-tx-hash).
	chain.RegisterAllCLIFlags(simulateCmd)

	simulateCmd.Flags().String("limits", "default", "Production limits to enforce during simulation: 'default' for prod defaults, path to a limits JSON file (e.g. from 'cre workflow limits export'), or 'none' to disable")
	simulateCmd.Flags().Bool(cmdcommon.SkipTypeChecksCLIFlag, false, "Skip TypeScript project typecheck during compilation (passes "+cmdcommon.SkipTypeChecksFlag+" to cre-compile)")
	simulateCmd.Flags().Bool(cmdcommon.NoMinifyCLIFlag, false, "Disable JS minification for TypeScript workflow builds (passes "+cmdcommon.NoMinifyFlag+" to cre-compile)")
	return simulateCmd
}

type handler struct {
	log            *zerolog.Logger
	runtimeContext *runtime.Context
	credentials    *credentials.Credentials
	validated      bool
}

func newHandler(ctx *runtime.Context) *handler {
	return &handler{
		log:            ctx.Logger,
		runtimeContext: ctx,
		credentials:    ctx.Credentials,
		validated:      false,
	}
}

func (h *handler) ResolveInputs(v *viper.Viper, creSettings *settings.Settings) (Inputs, error) {
	chain.Build(h.log)

	ctClients := make(map[string]map[uint64]chain.ChainClient)
	ctResolved := make(map[string]chain.ResolvedChains)
	ctKeys := make(map[string]interface{})

	for name, ct := range chain.All() {
		resolved, err := ct.ResolveClients(v)
		if err != nil {
			return Inputs{}, fmt.Errorf("failed to resolve %s clients: %w", name, err)
		}

		if len(resolved.Clients) > 0 {
			ctClients[name] = resolved.Clients
			ctResolved[name] = resolved
		}
	}

	// Check at least one chain type has clients
	totalClients := 0
	for _, fc := range ctClients {
		totalClients += len(fc)
	}
	if totalClients == 0 {
		target, _ := settings.GetTarget(v)
		if target == "" {
			target = "(none)"
		}
		return Inputs{}, fmt.Errorf(
			"no RPC URLs found for target %q\n\n"+
				"To fix:\n"+
				"  • Check that your project.yaml has an 'rpcs' section under the target %q\n"+
				"  • Ensure chain names are valid (run 'cre workflow supported-chains' to see all supported names)\n"+
				"  • Verify the correct target is selected via --target or CRE_TARGET",
			target, target,
		)
	}

	broadcast := v.GetBool("broadcast")
	for name, ct := range chain.All() {
		if _, ok := ctClients[name]; !ok {
			continue // no clients for this chain type; skip key resolution
		}
		key, err := ct.ResolveKey(creSettings, broadcast)
		if err != nil {
			return Inputs{}, err
		}
		if key != nil {
			ctKeys[name] = key
		}
	}

	httpTriggerPort := v.GetInt("http-trigger-port")
	if !v.IsSet("http-trigger-port") {
		httpTriggerPort = defaultHTTPTriggerServerPort
	}

	// At this point SetExecutionContext has already chdir'd into the workflow
	// directory, so its basename is the argument the user passed to
	// `cre workflow simulate`.
	workflowFolderName := ""
	if cwd, err := os.Getwd(); err == nil {
		workflowFolderName = filepath.Base(cwd)
	}

	return Inputs{
		WasmPath:           v.GetString("wasm"),
		WorkflowPath:       creSettings.Workflow.WorkflowArtifactSettings.WorkflowPath,
		ConfigPath:         cmdcommon.ResolveConfigPath(v, creSettings.Workflow.WorkflowArtifactSettings.ConfigPath),
		SecretsPath:        creSettings.Workflow.WorkflowArtifactSettings.SecretsPath,
		EngineLogs:         v.GetBool("engine-logs"),
		Broadcast:          v.GetBool("broadcast"),
		ChainTypeClients:   ctClients,
		ChainTypeResolved:  ctResolved,
		ChainTypeKeys:      ctKeys,
		WorkflowName:       creSettings.Workflow.UserWorkflowSettings.WorkflowName,
		NonInteractive:     v.GetBool("non-interactive"),
		HasTriggerIndex:    v.IsSet("trigger-index"),
		TriggerIndex:       v.GetInt("trigger-index"),
		HTTPPayload:        v.GetString("http-payload"),
		HTTPTriggerPort:    httpTriggerPort,
		ChainTypeInputs:    chain.CollectAllCLIInputs(v),
		Listen:             v.GetBool("listen"),
		LimitsPath:         v.GetString("limits"),
		SkipTypeChecks:     v.GetBool(cmdcommon.SkipTypeChecksCLIFlag),
		NoMinify:           v.GetBool(cmdcommon.NoMinifyCLIFlag),
		InvocationDir:      h.runtimeContext.InvocationDir,
		WorkflowFolderName: workflowFolderName,
	}, nil
}

func (h *handler) ValidateInputs(inputs Inputs) error {
	// URLs bypass the struct-level file/ascii/max validators.
	savedWasm := inputs.WasmPath
	savedConfig := inputs.ConfigPath
	if cmdcommon.IsURL(inputs.WasmPath) {
		inputs.WasmPath = ""
	}
	if cmdcommon.IsURL(inputs.ConfigPath) {
		inputs.ConfigPath = ""
	}

	validate, err := validation.NewValidator()
	if err != nil {
		return fmt.Errorf("failed to initialize validator: %w", err)
	}

	if err = validate.Struct(inputs); err != nil {
		return validate.ParseValidationErrors(err)
	}

	inputs.WasmPath = savedWasm
	inputs.ConfigPath = savedConfig

	rpcErr := ui.WithSpinner("Checking RPC connectivity...", func() error {
		var errs []error
		for name, ct := range chain.All() {
			resolved, ok := inputs.ChainTypeResolved[name]
			if !ok {
				continue
			}
			if err := ct.RunHealthCheck(resolved); err != nil {
				errs = append(errs, err)
			}
		}
		if len(errs) > 0 {
			return fmt.Errorf("RPC health check failed:\n%w", errors.Join(errs...))
		}
		return nil
	})
	if rpcErr != nil {
		// we don't block execution, just show the error to the user
		// because some RPCs in settings might not be used in workflow and some RPCs might have hiccups
		ui.Warning(fmt.Sprintf("Some RPCs in settings are not functioning properly, please check: %v", rpcErr))
	}

	h.validated = true
	return nil
}

func (h *handler) Execute(ctx context.Context, inputs Inputs) error {
	var wasmFileBinary []byte
	var err error

	if inputs.WasmPath != "" {
		if h.runtimeContext != nil {
			h.runtimeContext.Workflow.Language = constants.WorkflowLanguageWasm
		}
		if cmdcommon.IsURL(inputs.WasmPath) {
			ui.Dim("Fetching WASM binary from URL...")
			wasmFileBinary, err = cmdcommon.FetchURL(ctx, inputs.WasmPath)
			if err != nil {
				return fmt.Errorf("failed to fetch WASM from URL: %w", err)
			}
			ui.Success("Fetched WASM binary from URL")
		} else {
			ui.Dim("Reading pre-built WASM binary...")
			wasmFileBinary, err = os.ReadFile(inputs.WasmPath)
			if err != nil {
				return fmt.Errorf("failed to read WASM binary: %w", err)
			}
			ui.Success(fmt.Sprintf("Loaded WASM binary from %s", inputs.WasmPath))
		}
		wasmFileBinary, err = cmdcommon.EnsureRawWasm(wasmFileBinary)
		if err != nil {
			return fmt.Errorf("failed to decode WASM binary: %w", err)
		}
	} else {
		workflowDir, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("workflow directory: %w", err)
		}
		resolvedWorkflowPath, err := cmdcommon.ResolveWorkflowPath(workflowDir, inputs.WorkflowPath)
		if err != nil {
			return fmt.Errorf("workflow path: %w", err)
		}
		_, workflowMainFile, err := cmdcommon.WorkflowPathRootAndMain(resolvedWorkflowPath)
		if err != nil {
			return fmt.Errorf("workflow path: %w", err)
		}
		if h.runtimeContext != nil {
			h.runtimeContext.Workflow.Language = cmdcommon.GetWorkflowLanguage(workflowMainFile)
		}

		spinner := ui.NewSpinner()
		spinner.Start("Compiling workflow...")
		wasmFileBinary, err = cmdcommon.CompileWorkflowToWasm(ctx, resolvedWorkflowPath, cmdcommon.WorkflowCompileOptions{
			StripSymbols:   false,
			SkipTypeChecks: inputs.SkipTypeChecks,
			NoMinify:       inputs.NoMinify,
		})
		spinner.Stop()
		if err != nil {
			ui.Error("Build failed:")
			return fmt.Errorf("failed to compile workflow: %w", err)
		}
		h.log.Debug().Msg("Workflow compiled")
		ui.Success("Workflow compiled")
	}

	// Resolve simulation limits
	simLimits, err := ResolveLimits(inputs.LimitsPath)
	if err != nil {
		return fmt.Errorf("failed to resolve simulation limits: %w", err)
	}

	// WASM binary size pre-flight check
	if simLimits != nil {
		binaryLimit := simLimits.WASMBinarySize()
		if binaryLimit > 0 && len(wasmFileBinary) > binaryLimit {
			return limitExceeded(LimitWASMBinary, "WASM binary", uint64(len(wasmFileBinary)), uint64(binaryLimit), true,
				"Reduce compiled binary size (strip symbols, enable size-optimized build)")
		}

		compressedLimit := simLimits.WASMCompressedBinarySize()
		if compressedLimit > 0 {
			compressed, err := cmdcommon.CompressBrotli(wasmFileBinary)
			if err != nil {
				return fmt.Errorf("failed to compress brotli: %w", err)
			}
			if len(compressed) > compressedLimit {
				return limitExceeded(LimitWASMCompressedBinary, "WASM compressed binary", uint64(len(compressed)), uint64(compressedLimit), true,
					"Reduce compiled binary size — even compressed it exceeds the limit")
			}
		}

		ui.Success("Simulation limits enabled")
		ui.Dim(simLimits.LimitsSummary())
	}

	// Read the config file
	var config []byte
	if cmdcommon.IsURL(inputs.ConfigPath) {
		ui.Dim("Fetching config from URL...")
		config, err = cmdcommon.FetchURL(ctx, inputs.ConfigPath)
		if err != nil {
			return fmt.Errorf("failed to fetch config from URL: %w", err)
		}
		ui.Success("Fetched config from URL")
	} else if inputs.ConfigPath != "" {
		config, err = os.ReadFile(inputs.ConfigPath)
		if err != nil {
			return fmt.Errorf("failed to read config file: %w", err)
		}
	}

	ui.Dim(fmt.Sprintf("Binary hash: %s", cmdcommon.HashBytes(wasmFileBinary)))
	ui.Dim(fmt.Sprintf("Config hash: %s", cmdcommon.HashBytes(config)))

	// Read the secrets file
	var secrets []byte
	if inputs.SecretsPath != "" {
		secrets, err = os.ReadFile(inputs.SecretsPath)
		if err != nil {
			return fmt.Errorf("failed to read secrets file: %w", err)
		}

		secrets, err = ReplaceSecretNamesWithEnvVars(secrets)
		if err != nil {
			return fmt.Errorf("failed to replace secret names with environment variables: %w", err)
		}
	}

	// Set up context for signal handling
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGKILL)
	defer cancel()

	// if logger instance is set to DEBUG, that means verbosity flag is set by the user
	verbosity := h.log.GetLevel() == zerolog.DebugLevel

	err = run(ctx, wasmFileBinary, config, secrets, inputs, verbosity, simLimits)
	if err != nil {
		return err
	}

	h.showDeployAccessHint()

	return nil
}

func (h *handler) showDeployAccessHint() {
	if h.credentials == nil {
		return
	}

	deployAccess, err := h.credentials.GetDeploymentAccessStatus()
	if err != nil {
		return
	}

	if !deployAccess.HasAccess {
		ui.Line()
		message := ui.RenderSuccess("Simulation complete!") + " Ready to deploy your workflow?\n\n" +
			"Run " + ui.RenderCommand("cre account access") + " to request deployment access."
		ui.Box(message)
	}
}

// run instantiates the engine, starts it and blocks until the context is canceled.
func run(
	ctx context.Context,
	binary, config, secrets []byte,
	inputs Inputs,
	verbosity bool,
	simLimits *SimulationLimits,
) error {
	logCfg := logger.Config{Level: getLevel(verbosity, zapcore.InfoLevel)}
	simLogger := NewSimulationLogger(verbosity)

	engineLogCfg := logger.Config{Level: zapcore.FatalLevel}

	if inputs.EngineLogs {
		engineLogCfg.Level = logCfg.Level
	}

	engineLog, err := engineLogCfg.New()
	if err != nil {
		return fmt.Errorf("failed to create engine logger: %w", err)
	}

	// hookCtx is canceled whenever a fatal error occurs inside a lifecycle hook
	// that cannot return an error directly (e.g. simulatorInitialize, BeforeStart).
	// Canceling it unblocks the waitFn and causes Run() to stop.
	hookCtx, hookCancel := context.WithCancel(ctx)
	defer hookCancel()

	// lifecycleErr captures the first fatal error from any hook that calls os.Exit.
	// executionResultErr captures an error returned by the engine's execution result.
	// listen records whether the active trigger is running in --listen mode, so the
	// lifecycle hooks below know whether a per-execution error should end the whole
	// session or just be reported while the simulator keeps listening for the next request.
	var (
		lifecycleErr       error
		executionResultErr error
		listen             bool
	)

	// setLifecycleErr records the first lifecycle error and cancels hookCtx so
	// all blocking selects unblock and Run() returns promptly.
	setLifecycleErr := func(err error) {
		if lifecycleErr == nil {
			lifecycleErr = err
		}
		hookCancel()
	}

	// Channels to coordinate blocking. executionFinishedCh is buffered so multiple
	// runs (listen mode) can each signal completion without blocking the engine.
	initializedCh := make(chan struct{})
	executionFinishedCh := make(chan struct{}, 1)

	var manualTriggerCaps *ManualTriggers
	var beholderClient *beholder.Client
	simulatorInitialize := func(ctx context.Context, cfg simulator.RunnerConfig) (*capreg.Registry, []services.Service) {
		lggr := logger.Sugared(cfg.Lggr)
		// Create the registry and fake capabilities with specific loggers
		registryLggr := lggr.Named("Registry")
		registry := capreg.NewRegistry(registryLggr)
		registry.SetRegistryMetadata(&capreg.TestRegistryMetadata{})

		srvcs := []services.Service{}
		if cfg.EnableBeholder {
			beholderLggr := lggr.Named("Beholder")
			client, err := setupCustomBeholder(ctx, beholderLggr, verbosity, simLogger)
			if err != nil {
				setLifecycleErr(fmt.Errorf("failed to setup beholder: %w", err))
				return registry, srvcs
			}
			beholderClient = client
		}

		caps := initCapabilities(lggr.Named("Capabilities"))

		// Register chain-agnostic cron and HTTP triggers
		triggerLggr := lggr.Named("TriggerCapabilities")
		var err error
		manualTriggerCaps, err = NewManualTriggerCapabilities(ctx, triggerLggr, registry, caps, inputs.HTTPTriggerPort, simLimits)
		srvcs = append(srvcs, caps.Services...)
		if err != nil {
			setLifecycleErr(fmt.Errorf("failed to create trigger capabilities: %w", err))
			return registry, srvcs
		}
		srvcs = append(srvcs, manualTriggerCaps.ManualHTTPTrigger)

		// nil capLimits disables enforcement.
		var capLimits *cresettings.Workflows
		if simLimits != nil {
			capLimits = &simLimits.Workflows
		}

		// Register chain-type-specific capabilities
		for name, ct := range chain.All() {
			clients, ok := inputs.ChainTypeClients[name]
			if !ok || len(clients) == 0 {
				continue
			}

			ctSrvcs, err := ct.RegisterCapabilities(ctx, chain.CapabilityConfig{
				Registry:   registry,
				Clients:    clients,
				Forwarders: inputs.ChainTypeResolved[name].Forwarders,
				PrivateKey: inputs.ChainTypeKeys[name],
				Broadcast:  inputs.Broadcast,
				Limits:     capLimits,
				Logger:     triggerLggr,
			})
			if err != nil {
				setLifecycleErr(fmt.Errorf("failed to register %s capabilities: %w", name, err))
				return registry, srvcs
			}
			srvcs = append(srvcs, ctSrvcs...)
		}

		// Register chain-agnostic action capabilities (consensus, HTTP, confidential HTTP)
		computeLggr := lggr.Named("ActionsCapabilities")
		computeCaps, err := NewActionCapabilities(ctx, computeLggr, registry, caps, inputs.SecretsPath, simLimits)
		if err != nil {
			setLifecycleErr(fmt.Errorf("failed to create compute capabilities: %w", err))
			return registry, srvcs
		}

		// Start trigger capabilities
		if err := manualTriggerCaps.Start(ctx); err != nil {
			setLifecycleErr(fmt.Errorf("failed to start trigger capabilities: %w", err))
			return registry, srvcs
		}

		// Start compute capabilities
		for _, cap := range computeCaps {
			if err = cap.Start(ctx); err != nil {
				setLifecycleErr(fmt.Errorf("failed to start capability %s: %w", cap.Name(), err))
				return registry, srvcs
			}
		}

		srvcs = append(srvcs, computeCaps...)
		return registry, srvcs
	}

	// Create a holder for trigger info that will be populated in beforeStart
	triggerInfoAndBeforeStart := &TriggerInfoAndBeforeStart{}

	getManualTriggerCaps := func() *ManualTriggers { return manualTriggerCaps }
	var limitsWorkflows *cresettings.Workflows
	if simLimits != nil {
		limitsWorkflows = &simLimits.Workflows
	}
	if inputs.NonInteractive {
		triggerInfoAndBeforeStart.BeforeStart = makeBeforeStartNonInteractive(triggerInfoAndBeforeStart, inputs, getManualTriggerCaps, setLifecycleErr, limitsWorkflows)
	} else {
		triggerInfoAndBeforeStart.BeforeStart = makeBeforeStartInteractive(triggerInfoAndBeforeStart, inputs, getManualTriggerCaps, setLifecycleErr, limitsWorkflows)
	}

	waitFn := func(context.Context, simulator.RunnerConfig, *capreg.Registry, []services.Service) {
		// Wait for the engine to initialize, or bail out if a lifecycle error occurred.
		select {
		case <-initializedCh:
		case <-hookCtx.Done():
			return
		}

		if lifecycleErr != nil {
			return
		}

		// Manual trigger execution
		if triggerInfoAndBeforeStart.TriggerFunc == nil {
			setLifecycleErr(fmt.Errorf("trigger function not initialized"))
			return
		}
		if triggerInfoAndBeforeStart.TriggerToRun == nil {
			setLifecycleErr(fmt.Errorf("trigger to run not selected"))
			return
		}
		httpListen := inputs.Listen && triggerInfoAndBeforeStart.TriggerToRun.GetId() == "http-trigger@1.0.0-alpha"
		listen = inputs.Listen && (httpListen || triggerInfoAndBeforeStart.ListenSupported)
		if inputs.Listen && !listen {
			ui.Warning("--listen is not supported for this trigger type; ignoring")
		}
		if httpListen {
			runHTTPListen(hookCtx, inputs, triggerInfoAndBeforeStart, executionFinishedCh, simLogger, setLifecycleErr)
			return
		}

		for iteration := 0; ; iteration++ {
			if iteration > 0 {
				ui.Line()
				ui.Step(fmt.Sprintf("Listen: ready for next request (run #%d)", iteration+1))
				// Drain any stale completion signal so we wait for the new run's result.
				select {
				case <-executionFinishedCh:
				default:
				}
			}

			simLogger.Info("Running trigger", "trigger", triggerInfoAndBeforeStart.TriggerToRun.GetId())
			err := triggerInfoAndBeforeStart.TriggerFunc()
			if err != nil {
				if errors.Is(err, errHTTPTriggerRateLimited) {
					simLogger.Warn("Trigger rate limited, skipping execution", "trigger", triggerInfoAndBeforeStart.TriggerToRun.GetId(), "limit", err)
					if !listen {
						return
					}
					continue
				}
				setLifecycleErr(fmt.Errorf("failed to run trigger %s: %w", triggerInfoAndBeforeStart.TriggerToRun.GetId(), err))
				return
			}

			select {
			case <-executionFinishedCh:
				simLogger.Info("Execution finished signal received")
			case <-hookCtx.Done():
				simLogger.Info("Received interrupt signal, stopping execution")
				return
			case <-time.After(WorkflowExecutionTimeout):
				simLogger.Warn("Timeout waiting for execution to finish")
			}

			if !listen {
				return
			}
		}
	}
	simulatorCleanup := func(ctx context.Context, cfg simulator.RunnerConfig, registry *capreg.Registry, services []services.Service) {
		for _, service := range services {
			if service.Name() == "WorkflowEngine.WorkflowEngineV2" {
				simLogger.Info("Skipping WorkflowEngineV2")
				continue
			}

			if err := service.Close(); err != nil {
				simLogger.Error("Failed to close service", "service", service.Name(), "error", err)
			}
		}

		err := cleanupBeholder(beholderClient)
		if err != nil {
			simLogger.Warn("Failed to cleanup beholder", "error", err)
		}
	}
	emptyHook := func(context.Context, simulator.RunnerConfig, *capreg.Registry, []services.Service) {}

	simulator.NewRunner(&simulator.RunnerHooks{
		Initialize:  simulatorInitialize,
		BeforeStart: triggerInfoAndBeforeStart.BeforeStart,
		Wait:        waitFn,
		AfterRun:    emptyHook,
		Cleanup:     simulatorCleanup,
		Finally:     emptyHook,
	}).Run(hookCtx, inputs.WorkflowName, binary, config, secrets, simulator.RunnerConfig{
		EnableBeholder: true,
		Lggr:           engineLog,
		LifecycleHooks: v2.LifecycleHooks{
			OnInitialized: func(err error) {
				if err != nil {
					setLifecycleErr(fmt.Errorf("failed to initialize simulator: %w", err))
					return
				}
				simLogger.Info("Simulator Initialized")
				ui.Line()
				close(initializedCh)
			},
			OnRequirementsSet: logRequirements,
			OnExecutionError: func(msg string) {
				errMsg := msg
				// Engine-enforced limits (e.g. call count limits) produce "limit exceeded"
				// errors but don't go through our capability wrappers, so they lack the
				// remediation hint. Detect and append it here.
				if strings.Contains(strings.ToLower(msg), "limit exceeded") {
					errMsg += "\nThis limit mirrors a production constraint.\nUse 'cre workflow limits export' to customize limits, or --limits=none to disable."
				}
				// Engine-level execution errors are fatal even in --listen mode (they
				// indicate the harness itself broke, not just a bad request), so end
				// the whole session rather than continuing to listen.
				// Do not print here — root.go prints the returned error once after cleanup.
				executionResultErr = fmt.Errorf("workflow execution failed: %s", errMsg)
				hookCancel()
			},
			OnResultReceived: func(result *pb.ExecutionResult) {
				if result == nil || result.Result == nil {
					// OnExecutionError will handle the crash message.
					return
				}

				ui.Line()
				switch r := result.Result.(type) {
				case *pb.ExecutionResult_Value:
					v, err := values.FromProto(r.Value)
					if err != nil {
						ui.Error("Could not decode result")
						break
					}

					uw, err := v.Unwrap()
					if err != nil {
						ui.Error(fmt.Sprintf("Could not unwrap result: %v", err))
						break
					}

					j, err := json.MarshalIndent(uw, "", "  ")
					if err != nil {
						ui.Error("Could not json marshal the result")
						break
					}

					ui.Success("Workflow Simulation Result:")
					ui.Print(string(j))
				case *pb.ExecutionResult_Error:
					if listen {
						// In listen mode a single bad request shouldn't end the session;
						// report it and keep listening for the next one.
						ui.Error("Execution resulted in an error being returned: " + r.Error)
					} else {
						// Do not print here — root.go prints the returned error once after cleanup.
						executionResultErr = fmt.Errorf("workflow execution returned an error: %s", r.Error)
					}
				}
				ui.Line()
				select {
				case executionFinishedCh <- struct{}{}:
				default:
				}
			},
		},
		WorkflowSettingsCfgFn: func(cfg *cresettings.Workflows) {
			// Apply simulation limits to engine-level settings when --limits is set
			if simLimits != nil {
				applyEngineLimits(cfg, simLimits)
			} else if inputs.LimitsPath == "none" {
				disableEngineLimits(cfg)
			}
			// Always allow all chains in simulation, overriding any chain restrictions from limits
			cfg.ChainAllowed = commonsettings.PerChainSelector(
				commonsettings.Bool(true),
				map[string]bool{},
			)
			// The engine only sends WorkflowExecutionMetadata (workflow ID, owner, execution ID,
			// DON ID and F) while FeatureExecutionMetadataActivePeriod covers the execution, and
			// the default window is closed. Always open it in simulation so workflows can read
			// the metadata. The window starts at the zero time, which is what an execution
			// without a timestamp is checked against, so it holds whether or not execution
			// timestamps are enabled.
			cfg.FeatureExecutionMetadataActivePeriod = commonsettings.TimeRange(time.Time{}, executionMetadataWindowEnd)
		},
	})

	if lifecycleErr != nil {
		return lifecycleErr
	}
	if executionResultErr != nil {
		return executionResultErr
	}
	return nil
}

// teeRequirementSummary renders a short human-readable description of a TEE
// requirement (type and regions) for the confidential-execution acknowledgement.
func teeRequirementSummary(tee *pb.Tee) string {
	if tee == nil {
		return "TEE"
	}
	if ttr := tee.GetTeeTypesAndRegions(); ttr != nil {
		var parts []string
		for _, tr := range ttr.GetTeeTypeAndRegions() {
			name := strings.TrimPrefix(tr.GetType().String(), "TEE_TYPE_")
			if regions := tr.GetRegions(); len(regions) > 0 {
				parts = append(parts, fmt.Sprintf("%s (%s)", name, strings.Join(regions, ", ")))
			} else {
				parts = append(parts, name)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, ", ")
		}
	}
	if r := tee.GetAnyRegions(); r != nil {
		if regions := r.GetRegions(); len(regions) > 0 {
			return "TEE (" + strings.Join(regions, ", ") + ")"
		}
	}
	return "TEE"
}

// runHTTPListen serves the HTTP trigger's --listen mode: it keeps a single HTTP
// server running for the whole session and runs the trigger once per incoming
// request, instead of exiting after the first one. onErr is called instead of
// os.Exit when a fatal (session-ending) error occurs.
func runHTTPListen(ctx context.Context, inputs Inputs, triggerInfo *TriggerInfoAndBeforeStart, executionFinishedCh <-chan struct{}, simLogger *SimulationLogger, onErr func(error)) {
	if triggerInfo.TriggerWithPayload == nil {
		onErr(fmt.Errorf("HTTP trigger payload function not initialized"))
		return
	}

	payloadCh, closeServer, err := startHTTPListenPayloadServer(ctx, inputs.HTTPTriggerPort)
	if err != nil {
		onErr(fmt.Errorf("failed to start HTTP trigger server: %w", err))
		return
	}
	defer closeServer()

	runPayload := func(payload *httptypedapi.Payload) bool {
		simLogger.Info("Running trigger", "trigger", triggerInfo.TriggerToRun.GetId())
		if err := triggerInfo.TriggerWithPayload(payload); err != nil {
			if errors.Is(err, errHTTPTriggerRateLimited) {
				simLogger.Warn("Trigger rate limited, skipping execution", "trigger", triggerInfo.TriggerToRun.GetId(), "limit", err)
				return true
			}
			onErr(fmt.Errorf("failed to run trigger %s: %w", triggerInfo.TriggerToRun.GetId(), err))
			return false
		}

		select {
		case <-executionFinishedCh:
			simLogger.Info("Execution finished signal received")
		case <-ctx.Done():
			simLogger.Info("Received interrupt signal, stopping execution")
			return false
		case <-time.After(WorkflowExecutionTimeout):
			simLogger.Warn("Timeout waiting for execution to finish")
		}

		return true
	}

	iteration := 0
	if strings.TrimSpace(inputs.HTTPPayload) != "" {
		if triggerInfo.TriggerFunc == nil {
			onErr(fmt.Errorf("trigger function not initialized"))
			return
		}
		simLogger.Info("Running trigger", "trigger", triggerInfo.TriggerToRun.GetId())
		if err := triggerInfo.TriggerFunc(); err != nil {
			if errors.Is(err, errHTTPTriggerRateLimited) {
				simLogger.Warn("Trigger rate limited, skipping execution", "trigger", triggerInfo.TriggerToRun.GetId(), "limit", err)
			} else {
				onErr(fmt.Errorf("failed to run trigger %s: %w", triggerInfo.TriggerToRun.GetId(), err))
				return
			}
		} else {
			select {
			case <-executionFinishedCh:
				simLogger.Info("Execution finished signal received")
			case <-ctx.Done():
				simLogger.Info("Received interrupt signal, stopping execution")
				return
			case <-time.After(WorkflowExecutionTimeout):
				simLogger.Warn("Timeout waiting for execution to finish")
			}
			iteration = 1
		}
	}

	for {
		if iteration > 0 {
			ui.Line()
			ui.Step(fmt.Sprintf("Listen: ready for next request (run #%d)", iteration+1))
		}
		ui.Step(fmt.Sprintf("Waiting for HTTP request to start execution (listening on http://localhost:%d/trigger)...", inputs.HTTPTriggerPort))

		var payload *httptypedapi.Payload
		select {
		case payload = <-payloadCh:
		case <-ctx.Done():
			simLogger.Info("Received interrupt signal, stopping execution")
			return
		}

		if !runPayload(payload) {
			return
		}
		iteration++
	}
}

func startHTTPListenPayloadServer(ctx context.Context, port int) (<-chan *httptypedapi.Payload, func(), error) {
	payloadCh := make(chan *httptypedapi.Payload, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("/trigger", func(w http.ResponseWriter, r *http.Request) {
		input, err := parseHTTPTriggerRequest(r)
		if err != nil {
			http.Error(w, fmt.Sprintf("error processing request: %v", err), http.StatusBadRequest)
			return
		}

		select {
		case payloadCh <- &httptypedapi.Payload{Input: input}:
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "trigger queue is full", http.StatusTooManyRequests)
		}
	})

	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: time.Second,
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return nil, nil, err
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// Nothing to do here: startup errors are handled synchronously by
			// net.Listen above, and shutdown uses server.Close().
			return
		}
	}()
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()

	closeServer := func() {
		_ = server.Close()
		<-done
	}
	return payloadCh, closeServer, nil
}

func parseHTTPTriggerRequest(req *http.Request) ([]byte, error) {
	if req.Method != http.MethodPost {
		return nil, errors.New("gateway expects POST request")
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read request body: %w", err)
	}

	var rpcRequest struct {
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(body, &rpcRequest); err != nil {
		return nil, fmt.Errorf("failed to parse request body: %w", err)
	}

	return rpcRequest.Input, nil
}

type TriggerInfoAndBeforeStart struct {
	TriggerFunc        func() error
	TriggerWithPayload func(*httptypedapi.Payload) error
	ListenSupported    bool
	TriggerToRun       *pb.TriggerSubscription
	BeforeStart        func(ctx context.Context, cfg simulator.RunnerConfig, registry *capreg.Registry, services []services.Service, triggerSub []*pb.TriggerSubscription)
}

// makeBeforeStartInteractive builds the interactive BeforeStart closure.
// onErr is called instead of os.Exit when a fatal error occurs; it records
// the error and cancels the hook context so Run() unblocks and returns.
func makeBeforeStartInteractive(holder *TriggerInfoAndBeforeStart, inputs Inputs, manualTriggerCapsGetter func() *ManualTriggers, onErr func(error), limits *cresettings.Workflows) func(context.Context, simulator.RunnerConfig, *capreg.Registry, []services.Service, []*pb.TriggerSubscription) {
	return func(
		ctx context.Context,
		cfg simulator.RunnerConfig,
		registry *capreg.Registry,
		services []services.Service,
		triggerSub []*pb.TriggerSubscription,
	) {
		if len(triggerSub) == 0 {
			onErr(fmt.Errorf("no workflow triggers found; check your workflow source code and config"))
			return
		}

		var triggerIndex int
		if len(triggerSub) > 1 {
			opts := make([]ui.SelectOption[int], len(triggerSub))
			for i, trigger := range triggerSub {
				opts[i] = ui.SelectOption[int]{
					Label: fmt.Sprintf("%s %s", trigger.GetId(), trigger.GetMethod()),
					Value: i,
				}
			}

			ui.Line()
			selected, err := ui.Select("Workflow simulation ready. Please select a trigger:", opts)
			if err != nil {
				onErr(fmt.Errorf("trigger selection failed: %w", err))
				return
			}
			triggerIndex = selected

			holder.TriggerToRun = triggerSub[triggerIndex]
			ui.Line()
		} else {
			holder.TriggerToRun = triggerSub[0]
		}
		holder.TriggerToRun = triggerSub[triggerIndex]

		triggerRegistrationID := fmt.Sprintf("trigger_reg_1111111111111111111111111111111111111111111111111111111111111111_%d", triggerIndex)
		trigger := holder.TriggerToRun.Id
		manualTriggerCaps := manualTriggerCapsGetter()
		manualTriggerCaps.Capabilities.Select(triggerRegistrationID)

		switch trigger {
		case "cron-trigger@1.0.0":
			caps := manualTriggerCaps.Capabilities
			holder.ListenSupported = true
			holder.TriggerFunc = func() error {
				userPromptCtx, cancel := context.WithCancel(ctx)
				defer cancel()

				// Listening runs on the schedule, so only a single run can skip ahead to it.
				if !inputs.Listen {
					go func() {
						ui.Line()
						if ui.WaitForEnter(userPromptCtx, "Cron scheduler started. Press Enter to skip waiting...") {
							caps.Clock.Skip()
						}
					}()
				}

				return caps.WaitForTrigger(ctx)
			}
		case "http-trigger@1.0.0-alpha":
			payload, err := getHTTPTriggerPayloadFromInput(inputs.InvocationDir, inputs.HTTPPayload)
			if err != nil {
				onErr(fmt.Errorf("failed to get HTTP trigger payload: %w", err))
				return
			}
			if payload == nil {
				ui.Line()
				ui.Step("No input detected for http-trigger. Supply the payload using one of:")
				ui.Dim("1. POST JSON to the local trigger server, example:")
				ui.Dim(fmt.Sprintf(`     curl -X POST http://localhost:%d/trigger \`, inputs.HTTPTriggerPort))
				ui.Dim("          -H 'Content-Type: application/json' \\")
				ui.Dim("          -d '{\"input\":{\"key\":\"value\"}}'")
				ui.Dim("2. Re-run with --http-payload flag:")
				ui.Dim(`     --http-payload '{"key":"value"}'          (inline JSON)`)
				ui.Dim(`     --http-payload ./payload.json             (path to a JSON file)`)
				ui.Line()
			}
			holder.TriggerFunc = func() error {
				// Consume any inline payload on the first call; subsequent calls
				// (listen mode) listen on the local HTTP server.
				p := payload
				payload = nil
				if p == nil {
					ui.Step(fmt.Sprintf("Waiting for HTTP request to start execution (listening on http://localhost:%d/trigger)...", inputs.HTTPTriggerPort))
				}
				return manualTriggerCaps.ManualHTTPTrigger.ManualTrigger(ctx, triggerRegistrationID, p)
			}
			holder.TriggerWithPayload = func(payload *httptypedapi.Payload) error {
				return manualTriggerCaps.ManualHTTPTrigger.ManualTrigger(ctx, triggerRegistrationID, payload)
			}
		default:
			// Try each registered chain type
			handled := false
			for name, ct := range chain.All() {
				sel, ok := ct.ParseTriggerChainSelector(holder.TriggerToRun.GetId())
				if !ok {
					continue
				}

				if !ct.Supports(sel) {
					onErr(fmt.Errorf("%s unsupported or misconfigured chain for selector %d", name, sel))
					return
				}

				if inputs.Listen {
					listeningCT, ok := ct.(chain.ListeningChainType)
					if !ok {
						continue
					}
					listener, err := listeningCT.NewTriggerListener(ctx, sel, chain.TriggerParams{
						Clients:         inputs.ChainTypeClients[ct.Name()],
						Interactive:     true,
						Listen:          true,
						Limits:          limits,
						ChainTypeInputs: inputs.ChainTypeInputs,
						TriggerPayload:  holder.TriggerToRun.GetPayload(),
						WorkflowName:    inputs.WorkflowFolderName,
					})
					if err != nil {
						ui.Error(fmt.Sprintf("Failed to create %s trigger listener: %v", name, err))
						os.Exit(1)
					}
					handled = true
					holder.ListenSupported = true
					holder.TriggerFunc = func() error {
						triggerData, err := listener.Next(ctx)
						if err != nil {
							return err
						}
						return ct.ExecuteTrigger(ctx, sel, triggerRegistrationID, triggerData)
					}
					break
				}

				triggerData, err := getTriggerDataForChainType(ctx, ct, sel, holder.TriggerToRun, inputs, limits, true)
				if err != nil {
					onErr(fmt.Errorf("failed to get %s trigger data: %w", name, err))
					return
				}

				handled = true
				holder.TriggerFunc = func() error {
					return ct.ExecuteTrigger(ctx, sel, triggerRegistrationID, triggerData)
				}
				break
			}

			if !handled {
				onErr(fmt.Errorf("unsupported trigger type: %s", holder.TriggerToRun.Id))
				return
			}
		}
	}
}

// makeBeforeStartNonInteractive builds the non-interactive BeforeStart closure.
// onErr is called instead of os.Exit when a fatal error occurs; it records
// the error and cancels the hook context so Run() unblocks and returns.
func makeBeforeStartNonInteractive(holder *TriggerInfoAndBeforeStart, inputs Inputs, manualTriggerCapsGetter func() *ManualTriggers, onErr func(error), limits *cresettings.Workflows) func(context.Context, simulator.RunnerConfig, *capreg.Registry, []services.Service, []*pb.TriggerSubscription) {
	return func(
		ctx context.Context,
		cfg simulator.RunnerConfig,
		registry *capreg.Registry,
		services []services.Service,
		triggerSub []*pb.TriggerSubscription,
	) {
		if len(triggerSub) == 0 {
			onErr(fmt.Errorf("no workflow triggers found; check your workflow source code and config"))
			return
		}
		if inputs.TriggerIndex < 0 {
			onErr(fmt.Errorf("--trigger-index is required when --non-interactive is enabled"))
			return
		}
		if inputs.TriggerIndex >= len(triggerSub) {
			onErr(fmt.Errorf("invalid --trigger-index %d; available range: 0-%d", inputs.TriggerIndex, len(triggerSub)-1))
			return
		}

		holder.TriggerToRun = triggerSub[inputs.TriggerIndex]
		triggerRegistrationID := fmt.Sprintf("trigger_reg_1111111111111111111111111111111111111111111111111111111111111111_%d", inputs.TriggerIndex)
		trigger := holder.TriggerToRun.Id
		manualTriggerCaps := manualTriggerCapsGetter()
		manualTriggerCaps.Capabilities.Select(triggerRegistrationID)

		switch trigger {
		case "cron-trigger@1.0.0":
			caps := manualTriggerCaps.Capabilities
			holder.ListenSupported = true
			holder.TriggerFunc = func() error {
				// A single non-interactive run does not wait for the schedule. Listening runs on it.
				if !inputs.Listen {
					caps.Clock.Skip()
				}

				return caps.WaitForTrigger(ctx)
			}
		case "http-trigger@1.0.0-alpha":
			if strings.TrimSpace(inputs.HTTPPayload) == "" {
				onErr(fmt.Errorf("--http-payload is required for http-trigger@1.0.0-alpha in non-interactive mode"))
				return
			}
			payload, err := getHTTPTriggerPayloadFromInput(inputs.InvocationDir, inputs.HTTPPayload)
			if err != nil {
				onErr(fmt.Errorf("failed to parse HTTP trigger payload: %w", err))
				return
			}
			holder.TriggerFunc = func() error {
				p := payload
				payload = nil
				if p == nil {
					ui.Step(fmt.Sprintf("Waiting for HTTP request to start execution (listening on http://localhost:%d/trigger)...", inputs.HTTPTriggerPort))
				}
				return manualTriggerCaps.ManualHTTPTrigger.ManualTrigger(ctx, triggerRegistrationID, p)
			}
			holder.TriggerWithPayload = func(payload *httptypedapi.Payload) error {
				return manualTriggerCaps.ManualHTTPTrigger.ManualTrigger(ctx, triggerRegistrationID, payload)
			}
		default:
			// Try each registered chain type
			handled := false
			for name, ct := range chain.All() {
				sel, ok := ct.ParseTriggerChainSelector(holder.TriggerToRun.GetId())
				if !ok {
					continue
				}

				if !ct.Supports(sel) {
					onErr(fmt.Errorf("%s unsupported or misconfigured chain for selector %d", name, sel))
					return
				}

				if inputs.Listen {
					listeningCT, ok := ct.(chain.ListeningChainType)
					if !ok {
						continue
					}
					listener, err := listeningCT.NewTriggerListener(ctx, sel, chain.TriggerParams{
						Clients:         inputs.ChainTypeClients[ct.Name()],
						Interactive:     false,
						Listen:          true,
						Limits:          limits,
						ChainTypeInputs: inputs.ChainTypeInputs,
						TriggerPayload:  holder.TriggerToRun.GetPayload(),
						WorkflowName:    inputs.WorkflowFolderName,
					})
					if err != nil {
						ui.Error(fmt.Sprintf("Failed to create %s trigger listener: %v", name, err))
						os.Exit(1)
					}
					handled = true
					holder.ListenSupported = true
					holder.TriggerFunc = func() error {
						triggerData, err := listener.Next(ctx)
						if err != nil {
							return err
						}
						return ct.ExecuteTrigger(ctx, sel, triggerRegistrationID, triggerData)
					}
					break
				}

				triggerData, err := getTriggerDataForChainType(ctx, ct, sel, holder.TriggerToRun, inputs, limits, false)
				if err != nil {
					onErr(fmt.Errorf("failed to get %s trigger data: %w", name, err))
					return
				}

				handled = true
				holder.TriggerFunc = func() error {
					return ct.ExecuteTrigger(ctx, sel, triggerRegistrationID, triggerData)
				}
				break
			}

			if !handled {
				onErr(fmt.Errorf("unsupported trigger type: %s", holder.TriggerToRun.Id))
				return
			}
		}
	}
}

// getLevel returns the default zapcore.Level unless verbosity flag is set by the user, then it sets it to DebugLevel
func getLevel(verbosity bool, defaultLevel zapcore.Level) zapcore.Level {
	if verbosity {
		return zapcore.DebugLevel
	}
	return defaultLevel
}

// setupCustomBeholder sets up beholder with our custom telemetry writer. It installs the client
// as the global (libraries such as the workflow engine's default emitter still read it) and
// returns it so the caller can close it.
func setupCustomBeholder(ctx context.Context, lggr logger.Logger, verbosity bool, simLogger *SimulationLogger) (*beholder.Client, error) {
	writer := &telemetryWriter{lggr: lggr, verbose: verbosity, simLogger: simLogger}

	client, err := beholder.NewWriterClient(writer)
	if err != nil {
		return nil, err
	}

	if err := client.Start(ctx); err != nil {
		return nil, err
	}

	beholder.SetClient(client)

	return client, nil
}

// cleanupBeholder closes the client returned by setupCustomBeholder. A nil client means beholder
// was never started.
func cleanupBeholder(client *beholder.Client) error {
	if client == nil {
		return nil
	}

	return client.Close()
}

// getHTTPTriggerPayloadFromInput prompts user for HTTP trigger data. Relative paths are
// resolved against invocationDir so file references work from where the user ran
// the command even after SetExecutionContext switches cwd to the workflow dir.
func getHTTPTriggerPayloadFromInput(invocationDir, input string) (*httptypedapi.Payload, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return nil, nil
	}

	var jsonData map[string]interface{}

	// Resolve the path against the invocation directory so that relative paths
	// like ./production.json work from where the user ran the command, even though
	// the process cwd has been changed to the workflow subdirectory.
	resolvedPath := resolvePathFromInvocation(input, invocationDir)

	if _, err := os.Stat(resolvedPath); err == nil {
		data, err := os.ReadFile(resolvedPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read file %s: %w", resolvedPath, err)
		}
		if err := json.Unmarshal(data, &jsonData); err != nil {
			return nil, fmt.Errorf("failed to parse JSON from file %s: %w", resolvedPath, err)
		}
		ui.Success(fmt.Sprintf("Loaded JSON from file: %s", resolvedPath))
	} else if strings.HasPrefix(input, "{") {
		// Treat as direct JSON input
		if err := json.Unmarshal([]byte(input), &jsonData); err != nil {
			return nil, fmt.Errorf("failed to parse JSON: %w", err)
		}
		ui.Success("Parsed JSON input successfully")
	} else {
		return nil, fmt.Errorf("invalid JSON input: %s", input)
	}

	jsonDataBytes, err := json.Marshal(jsonData)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal JSON: %w", err)
	}
	payload := &httptypedapi.Payload{
		Input: jsonDataBytes,
		// Key is optional for simulation
	}

	ui.Success(fmt.Sprintf("Created HTTP trigger payload with %d fields", len(jsonData)))
	return payload, nil
}

// getTriggerDataForChainType resolves trigger data for a specific chain type.
// Each chain type defines its own trigger data format.
func getTriggerDataForChainType(ctx context.Context, ct chain.ChainType, selector uint64, triggerSub *pb.TriggerSubscription, inputs Inputs, limits *cresettings.Workflows, interactive bool) (interface{}, error) {
	return ct.ResolveTriggerData(ctx, selector, chain.TriggerParams{
		Clients:         inputs.ChainTypeClients[ct.Name()],
		Interactive:     interactive,
		Listen:          inputs.Listen,
		Limits:          limits,
		ChainTypeInputs: inputs.ChainTypeInputs,
		TriggerPayload:  triggerSub.GetPayload(),
		WorkflowName:    inputs.WorkflowFolderName,
	})
}

// resolvePathFromInvocation converts a (potentially relative) path to an absolute
// path anchored at invocationDir. Absolute paths and paths that are already
// reachable from the current working directory are returned unchanged.
func resolvePathFromInvocation(path, invocationDir string) string {
	if filepath.IsAbs(path) || invocationDir == "" {
		return path
	}
	return filepath.Join(invocationDir, path)
}

func logRequirements(_ string, requirements *pb.Requirements) {
	if requirements.Tee == nil || requirements.Tee.Item == nil {
		return
	}

	msg := &strings.Builder{}
	isError := false
	isWarn := false

	switch teet := requirements.Tee.Item.(type) {
	case *pb.Tee_AnyRegions:
		msg.WriteString("Handler requested TEE Execution")
		regionString(teet.AnyRegions.Regions, msg)
	case *pb.Tee_TeeTypesAndRegions:
		tsrs := teet.TeeTypesAndRegions.TeeTypeAndRegions
		if len(tsrs) == 0 {
			msg.WriteString("Workflow specifies of a specific type, but no types were provided. This is likely a mistake in the workflow definition. Simulation will proceed\n")
			isError = true
		}

		anyValid := false
		msg.WriteString("Trigger requested TEE Execution your trigger will run in one of the following Tees:\n")
		for _, trs := range tsrs {
			if trs.Type == pb.TeeType_TEE_TYPE_UNSPECIFIED {
				msg.WriteString("Unspecified TEE type in TEE selection will not match any TEEs, use any tee in your SDK instead\n")
				isWarn = true
			} else {
				anyValid = true
				teeTypeRegionString(trs, msg)
			}
		}

		if !anyValid {
			msg.WriteString("No valid TEEs found in the requested TEEs\n")
			isError = true
		}

	default:
		fmt.Fprintf(msg, "unknown TEE requirement type %T, try updating the CLI and re-running the workflow\n", teet)
		isError = true
	}

	msg.WriteString("The simulator is not a real TEE, and is meant to debug.\n")
	msg.WriteString("Do not use it for sensitive information.\n")
	msg.WriteString("During real execution, user logs for this trigger will not be visible, and will not leave the TEE.\n")
	msg.WriteString("They are presented in the simulator for debugging only.\n")
	if isError {
		ui.Error(msg.String())
		os.Exit(1)
	} else if isWarn {
		ui.Warning(msg.String())
	} else {
		ui.Box(msg.String())
	}

	ui.Line()
}

func teeTypeRegionString(tr *pb.TeeTypeAndRegions, sb *strings.Builder) (isWarn, isError bool) {
	switch tr.Type {
	case pb.TeeType_TEE_TYPE_AWS_NITRO:
		sb.WriteString("\t- AWS Nitro")
	default:
		isWarn = true
		fmt.Fprintf(sb, "\t- Unknown %d", tr.Type)
	}

	regionString(tr.Regions, sb)
	return
}

func regionString(regions []string, sb *strings.Builder) {
	if len(regions) == 0 {
		sb.WriteString("\n")
		return
	} else if len(regions) == 1 {
		sb.WriteString(" in ")
		sb.WriteString(regions[0])
		sb.WriteString("\n")
		return
	}

	sb.WriteString(" in one of these regions: ")
	sb.WriteString(strings.Join(regions, ", "))
	sb.WriteString("\n")
}
