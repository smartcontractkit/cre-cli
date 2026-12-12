package solana

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/gagliardetto/solana-go"
	solanarpc "github.com/gagliardetto/solana-go/rpc"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/smartcontractkit/capabilities/libs/capability/feature"
	solcap "github.com/smartcontractkit/chainlink-common/pkg/capabilities/v2/chain-capabilities/solana"
	"github.com/smartcontractkit/chainlink-common/pkg/config"
	"github.com/smartcontractkit/chainlink-common/pkg/logger"
	"github.com/smartcontractkit/chainlink-common/pkg/settings/cresettings"
	"github.com/smartcontractkit/chainlink-solana/pkg/solana/logpoller"
	logpollertypes "github.com/smartcontractkit/chainlink-solana/pkg/solana/logpoller/types"

	"github.com/smartcontractkit/cre-cli/internal/settings"
	"github.com/smartcontractkit/cre-cli/internal/ui"
)

type anchorEvent struct {
	programID solana.PublicKey
	data      []byte
}

// defaultListenPollInterval is how often the listener asks the RPC for the
// program's new transactions, matching the EVM log listener's cadence.
const defaultListenPollInterval = 3 * time.Second

// defaultSignaturePageLimit is the most signatures getSignaturesForAddress
// returns in one call.
const defaultSignaturePageLimit = 1000

// WaitForLogConfig describes a workflow's Solana log trigger subscription so the
// simulator can keep returning the events that match it.
type WaitForLogConfig struct {
	Selector     uint64
	Filter       *solcap.FilterLogTriggerRequest
	WorkflowName string
	// EventRateLimit enforces LogTrigger.EventRateLimit when set.
	EventRateLimit *config.Rate
	// PollInterval overrides the polling cadence for tests. Zero means default.
	PollInterval time.Duration
	// SignaturePageLimit overrides the getSignaturesForAddress page size for
	// tests. Zero means the RPC maximum.
	SignaturePageLimit int
}

// eventKey identifies one event: its transaction and its --solana-event-index.
type eventKey struct {
	sig   solana.Signature
	index int64
}

// SolanaLogTriggerListener follows a program's confirmed transactions and
// returns, one per Next call, the events that match the workflow's Solana log
// trigger. Each returned *solana.Log is built exactly as
// --solana-tx-sig <signature> --solana-event-index <LogIndex> builds it.
type SolanaLogTriggerListener struct {
	client       *solanarpc.Client
	filter       *solcap.FilterLogTriggerRequest
	program      solana.PublicKey
	eventSig     logpollertypes.EventSignature
	workflowName string
	poll         time.Duration
	pageLimit    int

	// cursor is the newest signature the listener has handled; polls ask the
	// RPC only for signatures after it. Zero until the program has any.
	cursor  solana.Signature
	pending []*solcap.Log
	seen    map[eventKey]struct{}

	heartbeat int
	limiter   *rate.Limiter
	limitText string
}

// NewSolanaLogTriggerListener validates the trigger's filter, prints what it
// waits for, and records the program's newest confirmed signature, so the
// listener only returns events from transactions that land after it starts.
func NewSolanaLogTriggerListener(ctx context.Context, client *solanarpc.Client, cfg WaitForLogConfig) (*SolanaLogTriggerListener, error) {
	filter := cfg.Filter
	if filter == nil || len(filter.GetAddress()) == 0 {
		return nil, fmt.Errorf("solana log trigger config is missing the program address; cannot wait for a matching event")
	}
	if len(filter.GetAddress()) != solana.PublicKeyLength {
		return nil, fmt.Errorf("solana log trigger program address must be %d bytes, got %d", solana.PublicKeyLength, len(filter.GetAddress()))
	}
	if strings.TrimSpace(filter.GetEventName()) == "" {
		return nil, fmt.Errorf("solana log trigger config is missing the event name; cannot wait for a matching event")
	}
	if len(filter.GetSubkeys()) > 0 {
		return nil, fmt.Errorf("--listen does not support Solana log triggers with Subkeys filters yet; " +
			"replay a known event with --solana-tx-sig and --solana-event-index instead")
	}
	if cpi := filter.GetCpiFilterConfig(); cpi != nil {
		if len(cpi.GetDestAddress()) != solana.PublicKeyLength {
			return nil, fmt.Errorf("CPI filter destination address must be %d bytes, got %d", solana.PublicKeyLength, len(cpi.GetDestAddress()))
		}
		if string(cpi.GetMethodName()) != logpollertypes.AnchorCPIMethodName {
			return nil, fmt.Errorf("unsupported CPI method name %q, only %q is supported", cpi.GetMethodName(), logpollertypes.AnchorCPIMethodName)
		}
	}

	program := solana.PublicKeyFromBytes(filter.GetAddress())
	printSolanaTriggerWaitHeader(cfg.Selector, program, filter, cfg.WorkflowName)

	poll := cfg.PollInterval
	if poll <= 0 {
		poll = defaultListenPollInterval
	}
	pageLimit := cfg.SignaturePageLimit
	if pageLimit <= 0 {
		pageLimit = defaultSignaturePageLimit
	}

	l := &SolanaLogTriggerListener{
		client:       client,
		filter:       filter,
		program:      program,
		eventSig:     logpollertypes.NewEventSignatureFromName(filter.GetEventName()),
		workflowName: cfg.WorkflowName,
		poll:         poll,
		pageLimit:    pageLimit,
		seen:         make(map[eventKey]struct{}),
	}
	if cfg.EventRateLimit != nil && cfg.EventRateLimit.Limit > 0 && cfg.EventRateLimit.Burst > 0 {
		l.limiter = rate.NewLimiter(cfg.EventRateLimit.Limit, cfg.EventRateLimit.Burst)
		l.limitText = cfg.EventRateLimit.String()
	}

	one := 1
	newest, err := client.GetSignaturesForAddressWithOpts(ctx, program, &solanarpc.GetSignaturesForAddressOpts{
		Limit:      &one,
		Commitment: solanarpc.CommitmentConfirmed,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to fetch the newest transaction for program %s: %w", program, err)
	}
	if len(newest) > 0 && newest[0] != nil {
		l.cursor = newest[0].Signature
		ui.Dim(fmt.Sprintf("Listening for transactions after %s (slot %d)...", l.cursor, newest[0].Slot))
	} else {
		ui.Dim(fmt.Sprintf("Program %s has no transactions yet; listening for the first one...", program))
	}
	return l, nil
}

// Next returns the next matching event as a *solana.Log. It keeps polling,
// logging RPC errors and retrying on the next tick, until an event matches or
// ctx ends.
func (l *SolanaLogTriggerListener) Next(ctx context.Context) (interface{}, error) {
	ticker := time.NewTicker(l.poll)
	defer ticker.Stop()

	for {
		if len(l.pending) > 0 {
			log := l.pending[0]
			l.pending = l.pending[1:]
			sig := solana.SignatureFromBytes(log.GetTxHash())
			ui.Success(fmt.Sprintf("Matching Solana event found in slot %d (tx %s, event index %d)",
				log.GetBlockNumber(), sig, log.GetLogIndex()))
			ui.Print(fmt.Sprintf("Replay with: %s", ui.RenderCommand(solanaReplayCommand(l.workflowName, sig.String(), fmt.Sprint(log.GetLogIndex())))))
			return log, nil
		}

		if err := l.pollOnce(ctx); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			ui.Dim(fmt.Sprintf("RPC error while listening for Solana events: %v (retrying)", err))
		}
		if len(l.pending) > 0 {
			continue
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// pollOnce handles every transaction that landed since the cursor, oldest
// first, queueing the events that match. It moves the cursor past each
// transaction it finishes, so an RPC error leaves the rest for the next poll.
func (l *SolanaLogTriggerListener) pollOnce(ctx context.Context) error {
	sigs, err := l.newSignatures(ctx)
	if err != nil {
		return err
	}

	for _, s := range sigs {
		if s.Err != nil {
			l.cursor = s.Signature
			continue
		}
		res, err := fetchSolanaTransaction(ctx, l.client, s.Signature)
		if err != nil {
			return err
		}
		if res.Meta.Err != nil {
			l.cursor = s.Signature
			continue
		}
		events, err := transactionEvents(s.Signature, res, l.filter)
		if err != nil {
			// Decoding is deterministic: retrying would fail the same way.
			ui.Warning(fmt.Sprintf("Skipping transaction %s: %v", s.Signature, err))
			l.cursor = s.Signature
			continue
		}
		for i, ev := range events {
			if !l.matches(ev) {
				continue
			}
			if err := l.enqueue(ev, s.Signature, res, uint64(i)); err != nil { // #nosec G115 -- i is a slice index
				ui.Warning(fmt.Sprintf("Skipping event %d of transaction %s: %v", i, s.Signature, err))
			}
		}
		l.cursor = s.Signature
	}

	l.heartbeat++
	if len(l.pending) == 0 && l.heartbeat%10 == 0 {
		ui.Dim("Still waiting for a matching Solana event...")
	}
	return nil
}

// newSignatures returns the program's confirmed signatures after the cursor,
// oldest first, paging back with `before` while pages come back full.
func (l *SolanaLogTriggerListener) newSignatures(ctx context.Context) ([]*solanarpc.TransactionSignature, error) {
	var all []*solanarpc.TransactionSignature
	var before solana.Signature
	for {
		limit := l.pageLimit
		page, err := l.client.GetSignaturesForAddressWithOpts(ctx, l.program, &solanarpc.GetSignaturesForAddressOpts{
			Limit:      &limit,
			Before:     before,
			Until:      l.cursor,
			Commitment: solanarpc.CommitmentConfirmed,
		})
		if err != nil {
			return nil, fmt.Errorf("getSignaturesForAddress: %w", err)
		}
		for _, s := range page {
			if s != nil {
				all = append(all, s)
			}
		}
		if len(page) < limit || len(all) == 0 {
			break
		}
		before = all[len(all)-1].Signature
	}
	slices.Reverse(all)
	return all, nil
}

// matches reports whether an event satisfies the trigger's filter the way
// the DON's log poller selects it: emitted by (or, with a CpiFilterConfig,
// sent by) the filter's program, and starting with the Anchor discriminator
// of the filter's event name.
func (l *SolanaLogTriggerListener) matches(ev anchorEvent) bool {
	if !ev.programID.Equals(l.program) {
		return false
	}
	return len(ev.data) >= len(l.eventSig) && bytes.Equal(ev.data[:len(l.eventSig)], l.eventSig[:])
}

// enqueue builds the event's log with the replay path's code and queues it,
// unless it was returned before or the event rate limit drops it.
func (l *SolanaLogTriggerListener) enqueue(ev anchorEvent, sig solana.Signature, res *solanarpc.GetTransactionResult, index uint64) error {
	log, err := solanaEventToLog(ev, sig, res, index)
	if err != nil {
		return err
	}
	key := eventKey{sig: sig, index: log.GetLogIndex()}
	if _, ok := l.seen[key]; ok {
		return nil
	}
	l.seen[key] = struct{}{}
	if l.limiter != nil && !l.limiter.Allow() {
		ui.Warning(fmt.Sprintf("Log trigger event rate limit exceeded (%s) — event dropped (tx %s, event index %d)",
			l.limitText, sig, index))
		return nil
	}
	l.pending = append(l.pending, log)
	return nil
}

func eventRateLimitFromLimits(limits *cresettings.Workflows) *config.Rate {
	if limits == nil {
		return nil
	}
	r := limits.LogTrigger.EventRateLimit.DefaultValue
	return &r
}

// printSolanaTriggerWaitHeader prints what the listener waits for, mirroring
// the EVM log trigger's wait header.
func printSolanaTriggerWaitHeader(selector uint64, program solana.PublicKey, filter *solcap.FilterLogTriggerRequest, workflowName string) {
	ui.Line()
	ui.Print(ui.RenderBold("Solana log trigger selected."))
	ui.Print("")
	ui.Print("Waiting for a matching Solana event...")
	ui.Print(fmt.Sprintf("Chain: %s", chainNameFromSelector(selector)))
	ui.Print(fmt.Sprintf("Program: %s", program))
	ui.Print(fmt.Sprintf("Event: %s", filter.GetEventName()))
	if cpi := filter.GetCpiFilterConfig(); cpi != nil {
		ui.Print(fmt.Sprintf("CPI: %s to %s", cpi.GetMethodName(), solana.PublicKeyFromBytes(cpi.GetDestAddress())))
	}
	ui.Print("Press Ctrl+C to stop the simulation.")
	ui.Print("")
	ui.Print("If you already have a transaction signature, restart with:")
	ui.Print(fmt.Sprintf("  %s", ui.RenderCommand(solanaReplayCommand(workflowName, "<signature>", "0"))))
	ui.Line()
}

func solanaReplayCommand(workflowName, sig, eventIndex string) string {
	if strings.TrimSpace(workflowName) == "" {
		workflowName = "<workflow>"
	}
	return fmt.Sprintf("cre workflow simulate %s --%s %s --%s %s", workflowName, TriggerInputTxSig, sig, TriggerInputEventIndex, eventIndex)
}

func GetSolanaTriggerLogWithFilter(ctx context.Context, client *solanarpc.Client, sigStr string, eventIndex uint64, filter *solcap.FilterLogTriggerRequest) (*solcap.Log, error) {
	return getSolanaTriggerLogFromValues(ctx, client, sigStr, eventIndex, filter)
}

func getSolanaTriggerLogFromValues(ctx context.Context, client *solanarpc.Client, sigStr string, eventIndex uint64, filter *solcap.FilterLogTriggerRequest) (*solcap.Log, error) {
	sigStr = strings.TrimSpace(sigStr)
	if sigStr == "" {
		return nil, fmt.Errorf("transaction signature cannot be empty")
	}
	sig, err := solana.SignatureFromBase58(sigStr)
	if err != nil {
		return nil, fmt.Errorf("invalid transaction signature %q: %w", sigStr, err)
	}

	res, err := fetchSolanaTransaction(ctx, client, sig)
	if err != nil {
		return nil, err
	}
	if res.Meta.Err != nil {
		return nil, fmt.Errorf("transaction %s failed on-chain and emitted no usable events: %v", sigStr, res.Meta.Err)
	}

	events, err := transactionEvents(sig, res, filter)
	if err != nil {
		return nil, err
	}

	if filter.GetCpiFilterConfig() != nil {
		if len(events) == 0 {
			return nil, fmt.Errorf("transaction %s emitted no matching CPI events", sigStr)
		}
		if eventIndex >= uint64(len(events)) {
			return nil, fmt.Errorf("event index %d out of range, transaction emitted %d matching CPI event(s)", eventIndex, len(events))
		}
		return solanaEventToLog(events[eventIndex], sig, res, eventIndex)
	}

	if len(events) == 0 {
		return nil, fmt.Errorf("transaction %s emitted no Anchor events ('Program data:' log lines)", sigStr)
	}
	if eventIndex >= uint64(len(events)) {
		return nil, fmt.Errorf("event index %d out of range, transaction emitted %d event(s)", eventIndex, len(events))
	}

	return solanaEventToLog(events[eventIndex], sig, res, eventIndex)
}

// fetchSolanaTransaction fetches a transaction the way the replay path reads
// it: base64 encoding, confirmed commitment, legacy and v0 messages. The
// result always carries metadata; the caller decides what a failed
// transaction means.
func fetchSolanaTransaction(ctx context.Context, client *solanarpc.Client, sig solana.Signature) (*solanarpc.GetTransactionResult, error) {
	maxVer := uint64(0)
	res, err := client.GetTransaction(ctx, sig, &solanarpc.GetTransactionOpts{
		Encoding:                       solana.EncodingBase64,
		Commitment:                     solanarpc.CommitmentConfirmed,
		MaxSupportedTransactionVersion: &maxVer,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to fetch transaction %s: %w", sig, err)
	}
	if res == nil || res.Meta == nil {
		return nil, fmt.Errorf("transaction %s has no metadata (not confirmed?)", sig)
	}
	return res, nil
}

// transactionEvents lists a fetched transaction's events in the order and
// numbering --solana-event-index uses, so an event's position in the returned
// slice is its event index:
//
//   - with a CpiFilterConfig, the CPI events chainlink-solana's CPI extractor
//     finds for the filter;
//   - otherwise, every program's "Program data:" lines, as
//     logpoller.ParseProgramLogs reads them.
//
// The replay path and SolanaLogTriggerListener both number events through
// this function.
func transactionEvents(sig solana.Signature, res *solanarpc.GetTransactionResult, filter *solcap.FilterLogTriggerRequest) ([]anchorEvent, error) {
	if filter.GetCpiFilterConfig() != nil {
		if res.Transaction == nil {
			return nil, fmt.Errorf("transaction %s has no transaction body", sig)
		}
		tx, err := res.Transaction.GetTransaction()
		if err != nil {
			return nil, fmt.Errorf("failed to decode transaction %s: %w", sig, err)
		}
		return extractSolanaCPIEvents(tx, res.Meta, filter)
	}
	return parseAnchorEvents(res.Meta.LogMessages)
}

func solanaEventToLog(ev anchorEvent, sig solana.Signature, res *solanarpc.GetTransactionResult, eventIndex uint64) (*solcap.Log, error) {
	if eventIndex > math.MaxInt64 {
		return nil, fmt.Errorf("event index %d exceeds int64 maximum", eventIndex)
	}

	log := &solcap.Log{
		Address:     ev.programID.Bytes(),
		Data:        ev.data,
		TxHash:      sig[:],
		BlockNumber: int64(res.Slot), // #nosec G115 -- slot fits int64 in practice
		LogIndex:    int64(eventIndex),
	}
	if len(ev.data) >= 8 {
		log.EventSig = ev.data[:8]
	}
	if res.BlockTime != nil {
		log.BlockTimestamp = uint64(res.BlockTime.Time().Unix()) // #nosec G115 -- unix seconds
	}
	return log, nil
}

func extractSolanaCPIEvents(tx *solana.Transaction, meta *solanarpc.TransactionMeta, filter *solcap.FilterLogTriggerRequest) ([]anchorEvent, error) {
	cfg := filter.GetCpiFilterConfig()
	if cfg == nil {
		return nil, nil
	}
	if len(filter.GetAddress()) != solana.PublicKeyLength {
		return nil, fmt.Errorf("CPI filter source address must be %d bytes, got %d", solana.PublicKeyLength, len(filter.GetAddress()))
	}
	if len(cfg.GetDestAddress()) != solana.PublicKeyLength {
		return nil, fmt.Errorf("CPI filter destination address must be %d bytes, got %d", solana.PublicKeyLength, len(cfg.GetDestAddress()))
	}
	if len(cfg.GetMethodName()) == 0 {
		return nil, fmt.Errorf("CPI filter method name cannot be empty")
	}
	if tx == nil {
		return nil, fmt.Errorf("transaction is nil")
	}
	if meta == nil {
		return nil, fmt.Errorf("transaction metadata is nil")
	}

	if string(cfg.GetMethodName()) != logpollertypes.AnchorCPIMethodName {
		return nil, fmt.Errorf("unsupported CPI method name %q, only %q is supported", cfg.GetMethodName(), logpollertypes.AnchorCPIMethodName)
	}

	cpiFilter := logpollertypes.Filter{
		Address: logpollertypes.PublicKey(solana.PublicKeyFromBytes(filter.GetAddress())),
		ExtraFilterConfig: logpollertypes.ExtraFilterConfig{
			DestProgram:     logpollertypes.PublicKey(solana.PublicKeyFromBytes(cfg.GetDestAddress())),
			MethodSignature: logpollertypes.AnchorCPIEventDiscriminator(),
		},
	}

	extractor := logpoller.NewCPIEventExtractor(logger.Sugared(logger.Nop()))
	extractor.AddFilter(cpiFilter)

	programEvents := extractor.ExtractCPIEvents(tx, meta, logpollertypes.BlockData{})
	events := make([]anchorEvent, 0, len(programEvents))
	for _, pe := range programEvents {
		programID, err := solana.PublicKeyFromBase58(pe.Program)
		if err != nil {
			return nil, fmt.Errorf("invalid CPI event source program %q: %w", pe.Program, err)
		}
		data, err := base64.StdEncoding.DecodeString(pe.Data)
		if err != nil {
			return nil, fmt.Errorf("failed to base64-decode CPI event data: %w", err)
		}
		events = append(events, anchorEvent{programID: programID, data: data})
	}
	return events, nil
}

func decodeLogTriggerConfig(payload *anypb.Any) (*solcap.FilterLogTriggerRequest, error) {
	if payload == nil {
		return nil, fmt.Errorf("trigger subscription has no payload")
	}
	cfg := &solcap.FilterLogTriggerRequest{}
	if _, err := feature.UnmarshalAny(payload, cfg); err != nil {
		return nil, fmt.Errorf("payload is not a FilterLogTriggerRequest: %w", err)
	}
	return cfg, nil
}

// parseAnchorEvents decodes the transaction's "Program data:" log lines via
// chainlink-solana's own log poller parser then flattens its per-instruction grouping
// into a single emission-ordered event list.
func parseAnchorEvents(logs []string) ([]anchorEvent, error) {
	outputs, err := logpoller.ParseProgramLogs(logs)
	if err != nil {
		return nil, fmt.Errorf("failed to parse program logs: %w", err)
	}

	var events []anchorEvent
	for _, out := range outputs {
		for _, ev := range out.Events {
			pid, err := solana.PublicKeyFromBase58(ev.Program)
			if err != nil {
				return nil, fmt.Errorf("invalid emitting program address %q: %w", ev.Program, err)
			}
			data, err := base64.StdEncoding.DecodeString(ev.Data)
			if err != nil {
				return nil, fmt.Errorf("failed to base64-decode event data: %w", err)
			}
			events = append(events, anchorEvent{programID: pid, data: data})
		}
	}
	return events, nil
}

func printSolanaTriggerReplayHeader(selector uint64, sig string, eventIndex uint64) {
	ui.Line()
	ui.Print(ui.RenderBold("Solana log trigger selected."))
	ui.Print("")
	ui.Print("Replaying event from a known transaction...")
	ui.Print(fmt.Sprintf("Chain: %s", chainNameFromSelector(selector)))
	ui.Print(fmt.Sprintf("Transaction: %s", sig))
	ui.Print(fmt.Sprintf("Event index: %d", eventIndex))
	ui.Print("Press Ctrl+C to stop the simulation.")
	ui.Line()
}

func chainNameFromSelector(selector uint64) string {
	if name, err := settings.GetChainNameByChainSelector(selector); err == nil && name != "" {
		return name
	}
	return fmt.Sprintf("chain-selector %d", selector)
}
