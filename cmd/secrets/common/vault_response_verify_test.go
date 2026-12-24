package common

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/smartcontractkit/chainlink-common/keystore/corekeys/ocr2key"
	vaultcommon "github.com/smartcontractkit/chainlink-common/pkg/capabilities/actions/vault"
	capabilitiespb "github.com/smartcontractkit/chainlink-common/pkg/capabilities/pb"
	"github.com/smartcontractkit/chainlink-common/pkg/jsonrpc2"
	capreg "github.com/smartcontractkit/chainlink-evm/gethwrappers/workflow/generated/capabilities_registry_wrapper_v2"
	"github.com/smartcontractkit/chainlink-protos/cre/go/values"
	"github.com/smartcontractkit/chainlink/v2/core/capabilities/vault/vaulttypes"
	"github.com/smartcontractkit/chainlink/v2/core/capabilities/vault/vaultutils"
	"github.com/smartcontractkit/chainlink/v2/core/utils"
	ocr2types "github.com/smartcontractkit/libocr/offchainreporting2plus/types"

	"github.com/smartcontractkit/cre-cli/cmd/secrets/common/vaultdon"
)

const testOCRContextHex = "000ec4f6a2ba011e909eccf64628855b848e08876a1edd938a1372a9e51adff100000000000000000000000000000000000000000000000000000000000004000000000000000000000000000000000000000000000000000000000000000000"

func attachMockVaultDONResolverWithOCRSigners(t *testing.T, h *Handler, signers []common.Address) {
	t.Helper()

	valueMap, err := values.WrapMap(map[string]any{
		"VaultPublicKey": "deadbeef",
		"Threshold":      1,
	})
	require.NoError(t, err)
	cfgBytes, err := proto.Marshal(&capabilitiespb.CapabilityConfig{
		DefaultConfig: values.ProtoMap(valueMap),
	})
	require.NoError(t, err)

	nodes := make([]capreg.INodeInfoProviderNodeInfo, len(signers))
	for i, addr := range signers {
		p2pID := [32]byte{byte(i + 1)}
		copy(nodes[i].Signer[:], addr.Bytes())
		nodes[i].P2pId = p2pID
	}

	reader := &mockCapRegReader{
		donIDs: []*big.Int{big.NewInt(1)},
		dons: map[uint32]capreg.CapabilitiesRegistryDONInfo{
			1: {
				Id: 1,
				F:  1,
				NodeP2PIds: func() [][32]byte {
					ids := make([][32]byte, len(nodes))
					for i := range nodes {
						ids[i] = nodes[i].P2pId
					}
					return ids
				}(),
				CapabilityConfigurations: []capreg.CapabilitiesRegistryCapabilityConfiguration{
					{CapabilityId: vaultcommon.CapabilityID, Config: cfgBytes},
				},
			},
		},
		nodes: nodes,
	}

	h.vaultDONResolver = vaultdon.NewResolver(reader, "zone-a")
	h.skipVaultValidation = false
}

func encodeSignedRPCBody(t *testing.T, requestID string, payload []byte, ctxHex string, sigs ...string) []byte {
	t.Helper()

	ctxBytes, err := hex.DecodeString(ctxHex)
	require.NoError(t, err)

	signatures := make([][]byte, 0, len(sigs))
	for _, sigHex := range sigs {
		sig, err := hex.DecodeString(sigHex)
		require.NoError(t, err)
		signatures = append(signatures, sig)
	}

	result := map[string]any{
		"payload":    json.RawMessage(payload),
		"context":    ctxBytes,
		"signatures": signatures,
	}
	resultJSON, err := json.Marshal(result)
	require.NoError(t, err)

	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      requestID,
		"result":  json.RawMessage(resultJSON),
	}
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	return body
}

func generateNodeKeys(t *testing.T, n int) ([]*ecdsa.PrivateKey, []common.Address) {
	t.Helper()
	keys := make([]*ecdsa.PrivateKey, n)
	addrs := make([]common.Address, n)
	for i := range keys {
		key, err := crypto.GenerateKey()
		require.NoError(t, err)
		keys[i] = key
		addrs[i] = crypto.PubkeyToAddress(key.PublicKey)
	}
	return keys, addrs
}

// makeSignedConsensusBody builds a gateway response body carrying an
// OCR-signed SignedOCRResponse whose payload embedds signedPayloadRequestID
// (the gateway owner-prefixed request id) and whose envelope id is
// envelopeRequestID (the user-facing request id).
func makeSignedConsensusBody(t *testing.T, envelopeRequestID, method, signedPayloadRequestID string, numSigners int) ([]byte, []common.Address) {
	t.Helper()

	createResp := &vaultcommon.CreateSecretsResponse{
		RequestId: signedPayloadRequestID,
		Responses: []*vaultcommon.CreateSecretResponse{
			{
				Id:      &vaultcommon.SecretIdentifier{Key: "W", Namespace: "", Owner: "foo"},
				Success: false,
				Error:   "failed to verify ciphertext: cannot unmarshal data: unexpected end of JSON input",
			},
		},
	}
	payload, err := vaultutils.ToCanonicalJSON(createResp)
	require.NoError(t, err)

	ctxBytes, err := hex.DecodeString(testOCRContextHex)
	require.NoError(t, err)

	keys, addrs := generateNodeKeys(t, numSigners)

	configDigest, err := ocr2types.BytesToConfigDigest(ctxBytes[:32])
	require.NoError(t, err)
	epoch := binary.BigEndian.Uint32(ctxBytes[32+27 : 32+31])
	round := ctxBytes[63]
	fullHash := ocr2key.ReportToSigData(ocr2types.ReportContext{
		ReportTimestamp: ocr2types.ReportTimestamp{
			ConfigDigest: configDigest,
			Epoch:        epoch,
			Round:        round,
		},
	}, []byte(payload))

	signatures := make([][]byte, numSigners)
	for i, key := range keys {
		sig, serr := crypto.Sign(fullHash, key)
		require.NoError(t, serr)
		signatures[i] = sig
	}

	sor := vaulttypes.SignedOCRResponse{
		Payload:    json.RawMessage(payload),
		Context:    ctxBytes,
		Signatures: signatures,
	}
	resultJSON, err := json.Marshal(sor)
	require.NoError(t, err)

	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      envelopeRequestID,
		"method":  method,
		"result":  json.RawMessage(resultJSON),
	}
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	return body, addrs
}

// makeSignedErrorBody builds a gateway error response body carrying node
// signatures over the response digest and request ID from the given keys.
func makeSignedErrorBody(t *testing.T, method, requestID string, keys []*ecdsa.PrivateKey) []byte {
	t.Helper()

	r := jsonrpc2.Response[vaulttypes.SignedOCRResponse]{
		Version: jsonrpc2.JsonRpcVersion,
		ID:      requestID,
		Method:  method,
		Error:   &jsonrpc2.WireError{Code: -32000, Message: "boom"},
	}
	digest, err := r.Digest()
	require.NoError(t, err)

	sigRequestID := vaulttypes.NodeSignatureRequestID(method, requestID)
	sigs := make([][]byte, len(keys))
	for i, key := range keys {
		sig, serr := utils.GenerateEthSignature(key, vaulttypes.NodeSignaturePayload(sigRequestID, digest))
		require.NoError(t, serr)
		sigs[i] = sig
	}
	r.NodeSignatures = sigs

	body, err := json.Marshal(&r)
	require.NoError(t, err)
	return body
}

func TestVerifyVaultGatewayResponse_SkipWhenOptedOut(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background(), skipVaultValidation: true}

	body := encodeSignedRPCBody(t, "req-1", []byte(`{"responses":[]}`),
		"00000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000",
		"d1067844e2849b404d903730c4cae19f090d53a578a1e8dc16ecbdc0285c1f186599108abbe0073b78bc148a6504907474ed3a6881df917e6d142cff70acfb5900",
	)

	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsCreate, "other-id", body)
	require.NoError(t, err)
}

func TestVerifyVaultGatewayResponse_RequestIDMismatch(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	body := encodeRPCBodyFromPayload(buildCreatePayloadProto(t))
	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsCreate, "expected-id", body)
	require.ErrorContains(t, err, "jsonrpc id mismatch")
}

func TestVerifyVaultGatewayResponse_EmptySignaturesRejected(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}
	attachMockVaultDONResolver(t, h, "deadbeef")

	requestID := "req-empty-sigs"
	body := encodeRPCBodyFromPayload(buildCreatePayloadProto(t))
	var resp testRPCResp
	require.NoError(t, json.Unmarshal(body, &resp))
	resp.ID = requestID
	body, err := json.Marshal(resp)
	require.NoError(t, err)

	// Verification passes; the error comes from the fixture's rejected secret, not from signatures.
	err = h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsCreate, requestID, body)
	require.ErrorContains(t, err, "vault response signature verification failed")
}

func TestVerifyVaultGatewayResponse_ValidSignatures(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-valid-sigs"
	body, addrs := makeSignedConsensusBody(t, requestID, vaulttypes.MethodSecretsCreate, "0xowner1::"+requestID, 2)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	// The signed payload carries one rejected secret; the signatures still verify.
	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsCreate, requestID, body)
	require.EqualError(t, err, "1 of 1 secret(s) failed to create")
}

func TestVerifyVaultGatewayResponse_SignedPayloadRequestIDNotBound(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-a"
	body, addrs := makeSignedConsensusBody(t, requestID, vaulttypes.MethodSecretsCreate, "0xowner1::req-b", 2)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsCreate, requestID, body)
	require.ErrorContains(t, err, "is not bound to request id")
}

func TestVerifyVaultGatewayResponse_SignedPayloadRequestIDMissingOwnerPrefix(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-a"
	body, addrs := makeSignedConsensusBody(t, requestID, vaulttypes.MethodSecretsCreate, vaulttypes.RequestIDSeparator+requestID, 2)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsCreate, requestID, body)
	require.ErrorContains(t, err, "missing the gateway owner prefix")
}

func TestVerifyVaultGatewayErrorResponse_ValidNodeSignatures(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-err-valid"
	keys, addrs := generateNodeKeys(t, 2)
	body := makeSignedErrorBody(t, vaulttypes.MethodSecretsDelete, requestID, keys)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsDelete, requestID, body)
	require.ErrorContains(t, err, "gateway returned JSON-RPC error")
	require.False(t, strings.Contains(err.Error(), "verification failed"), "verification must pass, got: %v", err)
}

func TestVerifyVaultGatewayErrorResponse_ClientRequestIDWithSeparator(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "client" + vaulttypes.RequestIDSeparator + "req-err-valid"
	keys, addrs := generateNodeKeys(t, 2)
	body := makeSignedErrorBody(t, vaulttypes.MethodSecretsDelete, requestID, keys)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsDelete, requestID, body)
	require.ErrorContains(t, err, "gateway returned JSON-RPC error")
	require.False(t, strings.Contains(err.Error(), "verification failed"), "verification must pass, got: %v", err)
}

func TestVerifyVaultGatewayErrorResponse_RequestIDMismatch(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-err-mismatch"
	keys, addrs := generateNodeKeys(t, 2)
	body := makeSignedErrorBody(t, vaulttypes.MethodSecretsDelete, requestID, keys)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsDelete, "different-request", body)
	require.ErrorContains(t, err, "jsonrpc id mismatch")
}

func TestVerifyVaultGatewayErrorResponse_InvalidNodeSignatures(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-err-invalid"
	_, addrs := generateNodeKeys(t, 2)
	outsiderKeys, _ := generateNodeKeys(t, 2)
	body := makeSignedErrorBody(t, vaulttypes.MethodSecretsDelete, requestID, outsiderKeys)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	err := h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsDelete, requestID, body)
	require.ErrorContains(t, err, "vault error response node signature verification failed")
}

func TestVerifyVaultGatewayErrorResponse_ReplayedForDifferentRequestRejected(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-err-replay"
	keys, addrs := generateNodeKeys(t, 2)
	// Signatures are bound to another request ID; replaying them under requestID must fail.
	body := makeSignedErrorBody(t, vaulttypes.MethodSecretsDelete, "some-earlier-request", keys)
	var resp jsonrpc2.Response[vaulttypes.SignedOCRResponse]
	require.NoError(t, json.Unmarshal(body, &resp))
	resp.ID = requestID
	body, err := json.Marshal(&resp)
	require.NoError(t, err)
	attachMockVaultDONResolverWithOCRSigners(t, h, addrs)

	err = h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsDelete, requestID, body)
	require.ErrorContains(t, err, "vault error response node signature verification failed")
}

func TestVerifyVaultGatewayErrorResponse_UnsignedGatewayErrorAccepted(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	h := &Handler{Log: &logger, execCtx: context.Background()}

	requestID := "req-err-unsigned"
	r := jsonrpc2.Response[vaulttypes.SignedOCRResponse]{
		Version: jsonrpc2.JsonRpcVersion,
		ID:      requestID,
		Method:  vaulttypes.MethodSecretsDelete,
		Error:   &jsonrpc2.WireError{Code: -32001, Message: "request timed out"},
	}
	body, err := json.Marshal(&r)
	require.NoError(t, err)

	err = h.ParseVaultGatewayResponse(vaulttypes.MethodSecretsDelete, requestID, body)
	require.ErrorContains(t, err, "gateway returned JSON-RPC error")
}

func TestJSONRPCRequestID(t *testing.T) {
	id, err := jsonRPCRequestID([]byte(`{"jsonrpc":"2.0","id":"abc-123","method":"vault.secrets.list"}`))
	require.NoError(t, err)
	require.Equal(t, "abc-123", id)

	_, err = jsonRPCRequestID([]byte(`{"jsonrpc":"2.0","method":"vault.secrets.list"}`))
	require.ErrorContains(t, err, "jsonrpc request id is empty")
}
