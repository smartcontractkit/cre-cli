package solana

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gagliardetto/solana-go"
	solanarpc "github.com/gagliardetto/solana-go/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"

	solcap "github.com/smartcontractkit/chainlink-common/pkg/capabilities/v2/chain-capabilities/solana"
	"github.com/smartcontractkit/chainlink-common/pkg/config"
	logpollertypes "github.com/smartcontractkit/chainlink-solana/pkg/solana/logpoller/types"

	"github.com/smartcontractkit/cre-cli/cmd/workflow/simulate/chain"
)

const testAnchorEventLogPrefix = "Program data: "

func mustPubkey(t *testing.T) solana.PublicKey {
	t.Helper()
	pk, err := solana.NewRandomPrivateKey()
	require.NoError(t, err)
	return pk.PublicKey()
}

func TestParseAnchorEvents_AttributesEmittingProgram(t *testing.T) {
	t.Parallel()

	prog := mustPubkey(t)
	inner := mustPubkey(t)
	ev0 := append([]byte{1, 2, 3, 4, 5, 6, 7, 8}, []byte("body0")...)
	ev1 := append([]byte{9, 9, 9, 9, 9, 9, 9, 9}, []byte("body1")...)

	logs := []string{
		"Program " + prog.String() + " invoke [1]",
		"Program log: Instruction: DoThing",
		testAnchorEventLogPrefix + base64.StdEncoding.EncodeToString(ev0),
		"Program " + inner.String() + " invoke [2]",
		testAnchorEventLogPrefix + base64.StdEncoding.EncodeToString(ev1),
		"Program " + inner.String() + " success",
		"Program " + prog.String() + " success",
	}

	events, err := parseAnchorEvents(logs)
	require.NoError(t, err)
	require.Len(t, events, 2)

	assert.Equal(t, prog, events[0].programID)
	assert.Equal(t, ev0, events[0].data)
	assert.Equal(t, inner, events[1].programID)
	assert.Equal(t, ev1, events[1].data)
}

func TestParseAnchorEvents_NoEvents(t *testing.T) {
	t.Parallel()

	prog := mustPubkey(t)
	logs := []string{
		"Program " + prog.String() + " invoke [1]",
		"Program log: Instruction: DoThing",
		"Program " + prog.String() + " success",
	}
	events, err := parseAnchorEvents(logs)
	require.NoError(t, err)
	assert.Empty(t, events)
}

func TestGetSolanaTriggerLogFromValues_Validation(t *testing.T) {
	t.Parallel()

	_, err := GetSolanaTriggerLogWithFilter(t.Context(), nil, "  ", 0, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "signature cannot be empty")

	_, err = GetSolanaTriggerLogWithFilter(t.Context(), nil, "not-base58!!", 0, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid transaction signature")
}

func TestExtractSolanaCPIEvents_AnchorEvent(t *testing.T) {
	t.Parallel()

	source := mustPubkey(t)
	dest := mustPubkey(t)
	other := mustPubkey(t)
	eventData := append([]byte{1, 2, 3, 4, 5, 6, 7, 8}, []byte("payload")...)
	methodSig := logpollertypes.AnchorCPIEventDiscriminator()
	instructionData := append(methodSig[:], eventData...)

	tx := &solana.Transaction{
		Message: solana.Message{
			AccountKeys: []solana.PublicKey{source, dest, other},
			Instructions: []solana.CompiledInstruction{
				{ProgramIDIndex: 0},
			},
		},
	}
	meta := &solanarpc.TransactionMeta{
		InnerInstructions: []solanarpc.InnerInstruction{
			{
				Index: 0,
				Instructions: []solanarpc.CompiledInstruction{
					{ProgramIDIndex: 2, Data: solana.Base58(instructionData), StackHeight: 2},
					{ProgramIDIndex: 1, Data: solana.Base58(instructionData), StackHeight: 2},
				},
			},
		},
	}
	filter := &solcap.FilterLogTriggerRequest{
		Address: source.Bytes(),
		CpiFilterConfig: &solcap.CPIFilterConfig{
			DestAddress: dest.Bytes(),
			MethodName:  []byte(logpollertypes.AnchorCPIMethodName),
		},
	}

	events, err := extractSolanaCPIEvents(tx, meta, filter)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, source, events[0].programID)
	assert.Equal(t, eventData, events[0].data)
}

func TestExtractSolanaCPIEvents_Validation(t *testing.T) {
	t.Parallel()

	source := mustPubkey(t)
	dest := mustPubkey(t)
	tx := &solana.Transaction{}
	meta := &solanarpc.TransactionMeta{}

	_, err := extractSolanaCPIEvents(tx, meta, &solcap.FilterLogTriggerRequest{
		Address: []byte{0x01},
		CpiFilterConfig: &solcap.CPIFilterConfig{
			DestAddress: dest.Bytes(),
			MethodName:  []byte(logpollertypes.AnchorCPIMethodName),
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "source address must be 32 bytes")

	_, err = extractSolanaCPIEvents(tx, meta, &solcap.FilterLogTriggerRequest{
		Address: source.Bytes(),
		CpiFilterConfig: &solcap.CPIFilterConfig{
			DestAddress: []byte{0x01},
			MethodName:  []byte(logpollertypes.AnchorCPIMethodName),
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "destination address must be 32 bytes")

	_, err = extractSolanaCPIEvents(tx, meta, &solcap.FilterLogTriggerRequest{
		Address: source.Bytes(),
		CpiFilterConfig: &solcap.CPIFilterConfig{
			DestAddress: dest.Bytes(),
		},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "method name cannot be empty")
}

func TestDecodeLogTriggerConfig(t *testing.T) {
	t.Parallel()

	_, err := decodeLogTriggerConfig(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no payload")

	wrong, err := anypb.New(durationpb.New(0))
	require.NoError(t, err)
	_, err = decodeLogTriggerConfig(wrong)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "FilterLogTriggerRequest")

	msg, err := anypb.New(&solcap.FilterLogTriggerRequest{EventName: "MessageEmitted"})
	require.NoError(t, err)
	cfg, err := decodeLogTriggerConfig(msg)
	require.NoError(t, err)
	assert.Equal(t, "MessageEmitted", cfg.GetEventName())
}

// ---------- --listen ----------

const testEventName = "MessageEmitted"

// mockTx is one transaction the mock RPC serves.
type mockTx struct {
	sig       solana.Signature
	slot      uint64
	failed    bool
	logs      []string
	tx        *solana.Transaction
	inner     []solanarpc.InnerInstruction
	blockTime int64
}

// mockSolanaRPC fakes the two JSON-RPC methods the listener and the replay
// path call: getSignaturesForAddress and getTransaction.
type mockSolanaRPC struct {
	mu  sync.Mutex
	srv *httptest.Server
	txs []*mockTx // oldest first
	// ignoreUntil makes getSignaturesForAddress return every signature,
	// as a lagging or reordering RPC might, to exercise the seen set.
	ignoreUntil    bool
	sigCalls       []map[string]any
	txCalls        map[string]int
	failNextGetTxs int
}

func newMockSolanaRPC(t *testing.T) *mockSolanaRPC {
	t.Helper()
	m := &mockSolanaRPC{txCalls: map[string]int{}}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage   `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")

		result, rpcErr := m.handle(req.Method, req.Params)
		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != "" {
			resp["error"] = map[string]any{"code": -32000, "message": rpcErr}
		} else {
			resp["result"] = result
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockSolanaRPC) client() *solanarpc.Client { return solanarpc.New(m.srv.URL) }

func (m *mockSolanaRPC) add(tx *mockTx) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tx.slot == 0 {
		tx.slot = uint64(100 + len(m.txs)) // #nosec G115 -- test data
	}
	m.txs = append(m.txs, tx)
}

func (m *mockSolanaRPC) handle(method string, params []json.RawMessage) (any, string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch method {
	case "getSignaturesForAddress":
		opts := map[string]any{}
		if len(params) > 1 {
			_ = json.Unmarshal(params[1], &opts)
		}
		m.sigCalls = append(m.sigCalls, opts)
		limit := 1000
		if l, ok := opts["limit"].(float64); ok {
			limit = int(l)
		}
		before, _ := opts["before"].(string)
		until, _ := opts["until"].(string)

		out := []map[string]any{}
		started := before == ""
		for i := len(m.txs) - 1; i >= 0; i-- { // newest first
			tx := m.txs[i]
			s := tx.sig.String()
			if !started {
				started = s == before
				continue
			}
			if s == until && !m.ignoreUntil {
				break
			}
			if len(out) == limit {
				break
			}
			var txErr any
			if tx.failed {
				txErr = map[string]any{"InstructionError": []any{0, "Custom"}}
			}
			out = append(out, map[string]any{
				"signature": s, "slot": tx.slot, "err": txErr,
				"memo": nil, "blockTime": tx.blockTime, "confirmationStatus": "confirmed",
			})
		}
		return out, ""

	case "getTransaction":
		var sigStr string
		_ = json.Unmarshal(params[0], &sigStr)
		m.txCalls[sigStr]++
		if m.failNextGetTxs > 0 {
			m.failNextGetTxs--
			return nil, "node is behind"
		}
		for _, tx := range m.txs {
			if tx.sig.String() != sigStr {
				continue
			}
			var txErr any
			if tx.failed {
				txErr = map[string]any{"InstructionError": []any{0, "Custom"}}
			}
			meta := map[string]any{
				"err": txErr, "fee": 5000, "preBalances": []uint64{}, "postBalances": []uint64{},
				"logMessages": tx.logs, "innerInstructions": tx.inner,
			}
			body := tx.tx
			if body == nil {
				body = minimalTx(tx.sig)
			}
			raw, err := body.MarshalBinary()
			if err != nil {
				return nil, err.Error()
			}
			return map[string]any{
				"slot": tx.slot, "blockTime": tx.blockTime, "meta": meta, "version": "legacy",
				"transaction": []string{base64.StdEncoding.EncodeToString(raw), "base64"},
			}, ""
		}
		return nil, ""
	}
	return nil, "unexpected method " + method
}

func minimalTx(sig solana.Signature, keys ...solana.PublicKey) *solana.Transaction {
	payer := solana.PublicKeyFromBytes(sig[:32])
	accountKeys := append([]solana.PublicKey{payer}, keys...)
	return &solana.Transaction{
		Signatures: []solana.Signature{sig},
		Message: solana.Message{
			Header:      solana.MessageHeader{NumRequiredSignatures: 1},
			AccountKeys: accountKeys,
		},
	}
}

func randomSig(t *testing.T) solana.Signature {
	t.Helper()
	var sig solana.Signature
	_, err := rand.Read(sig[:])
	require.NoError(t, err)
	return sig
}

func eventBytes(name string, body string) []byte {
	sig := logpollertypes.NewEventSignatureFromName(name)
	return append(sig[:], []byte(body)...)
}

// programLogs renders one top-level instruction of program that emits the
// given events, optionally after a nested call of other that logs its own
// "Program data:" line.
func invokeLogs(program solana.PublicKey, events ...[]byte) []string {
	out := []string{"Program " + program.String() + " invoke [1]"}
	for _, ev := range events {
		out = append(out, testAnchorEventLogPrefix+base64.StdEncoding.EncodeToString(ev))
	}
	return append(out, "Program "+program.String()+" success")
}

func nestedLogs(program, other solana.PublicKey, otherEvent, event []byte) []string {
	return []string{
		"Program " + program.String() + " invoke [1]",
		"Program " + other.String() + " invoke [2]",
		testAnchorEventLogPrefix + base64.StdEncoding.EncodeToString(otherEvent),
		"Program " + other.String() + " success",
		testAnchorEventLogPrefix + base64.StdEncoding.EncodeToString(event),
		"Program " + program.String() + " success",
	}
}

func newTestListener(t *testing.T, m *mockSolanaRPC, filter *solcap.FilterLogTriggerRequest, mutate ...func(*WaitForLogConfig)) *SolanaLogTriggerListener {
	t.Helper()
	cfg := WaitForLogConfig{Filter: filter, WorkflowName: "wf", PollInterval: 10 * time.Millisecond}
	for _, f := range mutate {
		f(&cfg)
	}
	l, err := NewSolanaLogTriggerListener(t.Context(), m.client(), cfg)
	require.NoError(t, err)
	return l
}

func nextLog(t *testing.T, l *SolanaLogTriggerListener) *solcap.Log {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := l.Next(ctx)
	require.NoError(t, err)
	log, ok := got.(*solcap.Log)
	require.True(t, ok)
	return log
}

// requireNoMoreLogs asserts Next keeps waiting: it polls a few times and
// returns only when its context ends.
func requireNoMoreLogs(t *testing.T, l *SolanaLogTriggerListener) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	got, err := l.Next(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, got)
}

func requireReplayEqual(t *testing.T, m *mockSolanaRPC, filter *solcap.FilterLogTriggerRequest, got *solcap.Log) {
	t.Helper()
	sig := solana.SignatureFromBytes(got.GetTxHash())
	replayed, err := GetSolanaTriggerLogWithFilter(t.Context(), m.client(), sig.String(), uint64(got.GetLogIndex()), filter) // #nosec G115 -- test
	require.NoError(t, err)
	require.True(t, proto.Equal(replayed, got), "listener log %v differs from replay %v", got, replayed)
}

func TestSolanaListener_LogIndexMatchesReplayNumbering(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program, other := mustPubkey(t), mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	l := newTestListener(t, m, filter)

	// The other program logs "Program data:" first, with the same
	// discriminator: it takes index 0 and must not match.
	tx := &mockTx{sig: randomSig(t), blockTime: 1_700_000_000,
		logs: nestedLogs(program, other, eventBytes(testEventName, "other"), eventBytes(testEventName, "mine"))}
	m.add(tx)

	got := nextLog(t, l)
	assert.Equal(t, int64(1), got.GetLogIndex())
	assert.Equal(t, program.Bytes(), got.GetAddress())
	assert.Equal(t, eventBytes(testEventName, "mine"), got.GetData())
	assert.Equal(t, tx.sig[:], got.GetTxHash())
	assert.Equal(t, int64(tx.slot), got.GetBlockNumber()) // #nosec G115 -- test
	assert.Equal(t, uint64(1_700_000_000), got.GetBlockTimestamp())
	requireReplayEqual(t, m, filter, got)
	requireNoMoreLogs(t, l)
}

func TestSolanaListener_MatchesAddressAndEventName(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program, other := mustPubkey(t), mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	l := newTestListener(t, m, filter)

	logs := invokeLogs(program,
		eventBytes("OtherEvent", "wrong name"), // 0
		eventBytes(testEventName, "first"),     // 1
		[]byte{1, 2, 3},                        // 2: too short for a discriminator
		eventBytes(testEventName, "second"),    // 3
	)
	logs = append(logs, invokeLogs(other, eventBytes(testEventName, "wrong program"))...) // 4
	m.add(&mockTx{sig: randomSig(t), logs: logs})

	first := nextLog(t, l)
	second := nextLog(t, l)
	assert.Equal(t, int64(1), first.GetLogIndex())
	assert.Equal(t, eventBytes(testEventName, "first"), first.GetData())
	assert.Equal(t, int64(3), second.GetLogIndex())
	assert.Equal(t, eventBytes(testEventName, "second"), second.GetData())
	requireReplayEqual(t, m, filter, first)
	requireReplayEqual(t, m, filter, second)
	requireNoMoreLogs(t, l)
}

func TestSolanaListener_MatchesCPIFilter(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	source, dest, other := mustPubkey(t), mustPubkey(t), mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{
		Address:   source.Bytes(),
		EventName: testEventName,
		CpiFilterConfig: &solcap.CPIFilterConfig{
			DestAddress: dest.Bytes(),
			MethodName:  []byte(logpollertypes.AnchorCPIMethodName),
		},
	}
	l := newTestListener(t, m, filter)

	cpiTag := logpollertypes.AnchorCPIEventDiscriminator()
	ix := func(ev []byte) solana.Base58 { return append(append([]byte{}, cpiTag[:]...), ev...) }
	sig := randomSig(t)
	tx := minimalTx(sig, source, dest, other)
	tx.Message.Instructions = []solana.CompiledInstruction{{ProgramIDIndex: 1}}
	m.add(&mockTx{sig: sig, tx: tx,
		logs: invokeLogs(source, eventBytes(testEventName, "a log line, not a CPI event")),
		inner: []solanarpc.InnerInstruction{{Index: 0, Instructions: []solanarpc.CompiledInstruction{
			{ProgramIDIndex: 3, Data: ix(eventBytes(testEventName, "to another program")), StackHeight: 2},
			{ProgramIDIndex: 2, Data: ix(eventBytes("OtherEvent", "wrong name")), StackHeight: 2},
			{ProgramIDIndex: 2, Data: ix(eventBytes(testEventName, "cpi")), StackHeight: 2},
		}}},
	})

	got := nextLog(t, l)
	assert.Equal(t, int64(1), got.GetLogIndex(), "index among the CPI extractor's events, as replay numbers them")
	assert.Equal(t, eventBytes(testEventName, "cpi"), got.GetData())
	assert.Equal(t, source.Bytes(), got.GetAddress())
	requireReplayEqual(t, m, filter, got)
	requireNoMoreLogs(t, l)
}

func TestSolanaListener_SkipsFailedTransactions(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program := mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	l := newTestListener(t, m, filter)

	failed := &mockTx{sig: randomSig(t), failed: true, logs: invokeLogs(program, eventBytes(testEventName, "reverted"))}
	ok := &mockTx{sig: randomSig(t), logs: invokeLogs(program, eventBytes(testEventName, "landed"))}
	m.add(failed)
	m.add(ok)

	got := nextLog(t, l)
	assert.Equal(t, ok.sig[:], got.GetTxHash())
	requireNoMoreLogs(t, l)
	m.mu.Lock()
	defer m.mu.Unlock()
	assert.Zero(t, m.txCalls[failed.sig.String()], "a failed signature is skipped without fetching it")
}

func TestSolanaListener_OnlyReturnsTransactionsAfterStart(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program := mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	m.add(&mockTx{sig: randomSig(t), logs: invokeLogs(program, eventBytes(testEventName, "old"))})
	l := newTestListener(t, m, filter)

	fresh := &mockTx{sig: randomSig(t), logs: invokeLogs(program, eventBytes(testEventName, "new"))}
	m.add(fresh)
	got := nextLog(t, l)
	assert.Equal(t, fresh.sig[:], got.GetTxHash())
	requireNoMoreLogs(t, l)
}

func TestSolanaListener_NeverReturnsAnEventTwice(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	m.ignoreUntil = true // every poll sees every signature again
	program := mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	l := newTestListener(t, m, filter)
	l.cursor = solana.Signature{} // and the listener never saw the old ones

	tx1 := &mockTx{sig: randomSig(t), logs: invokeLogs(program, eventBytes(testEventName, "a"), eventBytes(testEventName, "b"))}
	m.add(tx1)
	a, b := nextLog(t, l), nextLog(t, l)
	assert.Equal(t, []int64{0, 1}, []int64{a.GetLogIndex(), b.GetLogIndex()})
	requireNoMoreLogs(t, l)

	tx2 := &mockTx{sig: randomSig(t), logs: invokeLogs(program, eventBytes(testEventName, "c"))}
	m.add(tx2)
	c := nextLog(t, l)
	assert.Equal(t, tx2.sig[:], c.GetTxHash())
	requireNoMoreLogs(t, l)
}

func TestSolanaListener_PagesThroughSignatures(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program := mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	m.add(&mockTx{sig: randomSig(t)}) // the cursor
	l := newTestListener(t, m, filter, func(c *WaitForLogConfig) { c.SignaturePageLimit = 2 })

	var want [][]byte
	for i := range 5 {
		tx := &mockTx{sig: randomSig(t), logs: invokeLogs(program, eventBytes(testEventName, fmt.Sprint(i)))}
		m.add(tx)
		want = append(want, tx.sig[:])
	}

	var got [][]byte
	for range want {
		got = append(got, nextLog(t, l).GetTxHash())
	}
	assert.Equal(t, want, got, "every transaction, oldest first")
	requireNoMoreLogs(t, l)

	m.mu.Lock()
	defer m.mu.Unlock()
	usedBefore := 0
	for _, call := range m.sigCalls {
		if _, ok := call["before"]; ok {
			usedBefore++
			assert.Equal(t, "confirmed", call["commitment"])
		}
	}
	assert.GreaterOrEqual(t, usedBefore, 2, "five signatures in pages of two take two follow-up pages")
}

func TestSolanaListener_RetriesRPCErrors(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program := mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	l := newTestListener(t, m, filter)

	tx := &mockTx{sig: randomSig(t), logs: invokeLogs(program, eventBytes(testEventName, "x"))}
	m.mu.Lock()
	m.failNextGetTxs = 2
	m.mu.Unlock()
	m.add(tx)

	got := nextLog(t, l)
	assert.Equal(t, tx.sig[:], got.GetTxHash())
	requireNoMoreLogs(t, l)
}

func TestSolanaListener_EventRateLimitDropsExcess(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program := mustPubkey(t)
	filter := &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName}
	l := newTestListener(t, m, filter, func(c *WaitForLogConfig) {
		c.EventRateLimit = &config.Rate{Limit: rate.Every(time.Hour), Burst: 2}
	})

	m.add(&mockTx{sig: randomSig(t), logs: invokeLogs(program,
		eventBytes(testEventName, "1"), eventBytes(testEventName, "2"),
		eventBytes(testEventName, "3"), eventBytes(testEventName, "4"))})

	a, b := nextLog(t, l), nextLog(t, l)
	assert.Equal(t, []int64{0, 1}, []int64{a.GetLogIndex(), b.GetLogIndex()})
	requireNoMoreLogs(t, l)
}

func TestSolanaListener_RejectsUnsupportedFilters(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	program := mustPubkey(t)

	tests := []struct {
		name   string
		filter *solcap.FilterLogTriggerRequest
		errSub string
	}{
		{"no address", &solcap.FilterLogTriggerRequest{EventName: testEventName}, "missing the program address"},
		{"short address", &solcap.FilterLogTriggerRequest{Address: []byte{1}, EventName: testEventName}, "must be 32 bytes"},
		{"no event name", &solcap.FilterLogTriggerRequest{Address: program.Bytes()}, "missing the event name"},
		{"subkeys", &solcap.FilterLogTriggerRequest{Address: program.Bytes(), EventName: testEventName,
			Subkeys: []*solcap.SubkeyConfig{{Path: []string{"sender"}}}}, "Subkeys"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := NewSolanaLogTriggerListener(t.Context(), m.client(), WaitForLogConfig{Filter: tt.filter})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.errSub)
		})
	}
}

func TestSolanaChainType_NewTriggerListener_RejectsTxSig(t *testing.T) {
	t.Parallel()
	m := newMockSolanaRPC(t)
	payload, err := anypb.New(&solcap.FilterLogTriggerRequest{Address: mustPubkey(t).Bytes(), EventName: testEventName})
	require.NoError(t, err)
	ct := &SolanaChainType{}
	params := chain.TriggerParams{
		Clients:         map[uint64]chain.ChainClient{1: m.client()},
		Listen:          true,
		TriggerPayload:  payload,
		ChainTypeInputs: map[string]string{TriggerInputTxSig: randomSig(t).String()},
	}

	_, err = ct.NewTriggerListener(t.Context(), 1, params)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--listen cannot be combined with --solana-tx-sig")

	params.ChainTypeInputs = map[string]string{}
	l, err := ct.NewTriggerListener(t.Context(), 1, params)
	require.NoError(t, err)
	assert.IsType(t, &SolanaLogTriggerListener{}, l)
}
