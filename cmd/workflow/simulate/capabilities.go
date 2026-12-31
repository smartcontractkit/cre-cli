package simulate

import (
	"context"
	"fmt"

	consensusservice "github.com/smartcontractkit/capabilities/internalcapabilities/consensus/service"
	cronservice "github.com/smartcontractkit/capabilities/scheduler/cron/service"
	capreg "github.com/smartcontractkit/chainlink-common/pkg/capabilities/registry"
	confhttpserver "github.com/smartcontractkit/chainlink-common/pkg/capabilities/v2/actions/confidentialhttp/server"
	httpserver "github.com/smartcontractkit/chainlink-common/pkg/capabilities/v2/actions/http/server"
	httptrigger "github.com/smartcontractkit/chainlink-common/pkg/capabilities/v2/triggers/http/server"
	"github.com/smartcontractkit/chainlink-common/pkg/config"
	"github.com/smartcontractkit/chainlink-common/pkg/logger"
	"github.com/smartcontractkit/chainlink-common/pkg/services"
	"github.com/smartcontractkit/chainlink/v2/core/capabilities/fakes"

	"github.com/smartcontractkit/cre-cli/internal/migration"
)

// ManualTriggers holds chain-agnostic trigger services used in simulation.
type ManualTriggers struct {
	// Capabilities are the capabilities from the capabilities repo.
	Capabilities      *Capabilities
	ManualHTTPTrigger *ManualHTTPTriggerService
}

// NewManualTriggerCapabilities creates and registers cron and HTTP trigger capabilities.
// These are chain-agnostic and shared across all chain types.
func NewManualTriggerCapabilities(ctx context.Context, lggr logger.Logger, registry *capreg.Registry, caps *Capabilities, httpTriggerPort int, limits *SimulationLimits) (*ManualTriggers, error) {
	if err := caps.Add(ctx, registry, cronservice.New); err != nil {
		return nil, err
	}

	var httpTriggerRateLimit *config.Rate
	if limits != nil {
		rate := limits.HTTPTriggerRateLimit()
		httpTriggerRateLimit = &rate
	}
	manualHTTPTrigger := NewManualHTTPTriggerService(lggr, httpTriggerPort, httpTriggerRateLimit)
	manualHTTPTriggerServer := httptrigger.NewHTTPServer(manualHTTPTrigger)
	if err := registry.Add(ctx, migration.Wrap(manualHTTPTriggerServer)); err != nil {
		return nil, err
	}

	return &ManualTriggers{
		Capabilities:      caps,
		ManualHTTPTrigger: manualHTTPTrigger,
	}, nil
}

// Start starts the HTTP trigger service. Capabilities from the capabilities repo are started when they are built.
func (m *ManualTriggers) Start(ctx context.Context) error {
	return m.ManualHTTPTrigger.Start(ctx)
}

// Close closes the HTTP trigger service. Capabilities from the capabilities repo are closed with their services.
func (m *ManualTriggers) Close() error {
	return m.ManualHTTPTrigger.Close()
}

// NewActionCapabilities registers the chain-agnostic action capabilities with the capability registry. Consensus
// comes from the capabilities repo and runs for real over an in-process DON; the rest are fakes.
func NewActionCapabilities(ctx context.Context, lggr logger.Logger, registry *capreg.Registry, repoCaps *Capabilities, secretsPath string, limits *SimulationLimits) ([]services.Service, error) {
	caps := make([]services.Service, 0)

	// Consensus. Its services are tracked on repoCaps, so there is nothing to start or close here.
	if err := repoCaps.Add(ctx, registry, consensusservice.New); err != nil {
		return nil, fmt.Errorf("failed to create consensus capability: %w", err)
	}

	// HTTP Action
	httpAction := fakes.NewDirectHTTPAction(lggr)
	var httpCap httpserver.ClientCapability = httpAction
	if limits != nil {
		httpCap = NewLimitedHTTPAction(httpAction, limits)
	}
	httpActionServer := httpserver.NewClientServer(httpCap)
	if err := registry.Add(ctx, migration.Wrap(httpActionServer)); err != nil {
		return nil, err
	}
	caps = append(caps, httpActionServer)

	// Conf HTTP Action
	confHTTPAction := fakes.NewDirectConfidentialHTTPAction(lggr, secretsPath)
	var confHTTPCap confhttpserver.ClientCapability = confHTTPAction
	if limits != nil {
		confHTTPCap = NewLimitedConfidentialHTTPAction(confHTTPAction, limits, lggr)
	}
	confHTTPActionServer := confhttpserver.NewClientServer(confHTTPCap)
	if err := registry.Add(ctx, migration.Wrap(confHTTPActionServer)); err != nil {
		return nil, err
	}
	caps = append(caps, confHTTPActionServer)

	return caps, nil
}
