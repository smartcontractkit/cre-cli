package client

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/smartcontractkit/chainlink-testing-framework/seth"

	"github.com/smartcontractkit/cre-cli/internal/constants"
)

type mockWorkflowRegistryV2Contract struct {
	mock.Mock
}

func (m *mockWorkflowRegistryV2Contract) AllowlistRequest(opts *bind.TransactOpts, requestDigest [32]byte, expiryTimestamp uint32) (*gethtypes.Transaction, error) {
	args := m.Called(opts, requestDigest, expiryTimestamp)
	tx, _ := args.Get(0).(*gethtypes.Transaction)
	return tx, args.Error(1)
}

func (m *mockWorkflowRegistryV2Contract) IsRequestAllowlisted(opts *bind.CallOpts, owner common.Address, requestDigest [32]byte) (bool, error) {
	args := m.Called(opts, owner, requestDigest)
	return args.Bool(0), args.Error(1)
}

func newTestWRC(t *testing.T) *WorkflowRegistryV2Client {
	t.Helper()
	logger := zerolog.Nop()
	mockEth := new(ethclient.Client)

	return &WorkflowRegistryV2Client{
		TxClient: TxClient{
			Logger:    &logger,
			EthClient: &seth.Client{Client: mockEth},
		},
		ContractAddress: common.HexToAddress("0x1234"),
	}
}

func TestIsRequestAllowlisted_Success(t *testing.T) {
	wrc := newTestWRC(t)
	mc := new(mockWorkflowRegistryV2Contract)
	wrc.Wr = mc

	owner := common.HexToAddress("0xabc0000000000000000000000000000000000abc")
	reqDigest := [32]byte{0: 1}

	mc.On(
		"IsRequestAllowlisted",
		mock.AnythingOfType("*bind.CallOpts"),
		owner,
		reqDigest,
	).Return(true, nil).Once()

	ok, err := wrc.IsRequestAllowlisted(context.Background(), owner, reqDigest)
	assert.NoError(t, err)
	assert.True(t, ok)

	mc.AssertExpectations(t)
}

func TestIsRequestAllowlisted_ContractError(t *testing.T) {
	wrc := newTestWRC(t)
	mc := new(mockWorkflowRegistryV2Contract)
	wrc.Wr = mc

	owner := common.HexToAddress("0xdef0000000000000000000000000000000000def")
	reqDigest := [32]byte{0: 1}

	mc.On(
		"IsRequestAllowlisted",
		mock.AnythingOfType("*bind.CallOpts"),
		owner,
		reqDigest,
	).Return(false, errors.New("revert: not allowed")).Once()

	ok, err := wrc.IsRequestAllowlisted(context.Background(), owner, reqDigest)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not allowed")
	assert.False(t, ok)

	mc.AssertExpectations(t)
}

func TestCallContractMethodV2_ErrorWrapped(t *testing.T) {
	// Ensure errors from the inner call are propagated via DecodeSendErr without panic.
	wrc := newTestWRC(t) // provides EthClient so DecodeSendErr can be called safely

	_, err := callContractMethodV2[string](wrc, func() (string, error) {
		return "", errors.New("boom")
	})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "boom")
}

func TestAllowlistRequest_Errors(t *testing.T) {
	otherErr := errors.New("error type: SomethingElse, error values: []: execution reverted")

	tests := []struct {
		name        string
		contractErr error
		wantErr     error
	}{
		{
			name:        "expiry revert is replaced with a readable message",
			contractErr: errors.New("error type: InvalidExpiryTimestamp, error values: [[1 2 3] 1798164778 172800]: execution reverted"),
			wantErr:     errAllowlistExpiryRejected,
		},
		{
			name:        "other errors are returned unchanged",
			contractErr: otherErr,
			wantErr:     otherErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := zerolog.New(&logs).Level(zerolog.InfoLevel)

			wrc := newTestWRC(t)
			wrc.Logger = &logger
			wrc.config.TxType = Raw
			mc := new(mockWorkflowRegistryV2Contract)
			wrc.Wr = mc

			mc.On("AllowlistRequest", mock.Anything, mock.Anything, mock.Anything).
				Return(nil, tc.contractErr).Once()

			txOut, err := wrc.AllowlistRequest(context.Background(), [32]byte{1}, 48*time.Hour)

			assert.Nil(t, txOut)
			assert.Equal(t, tc.wantErr, err)
			assert.Empty(t, logs.String(), "the error must not also be logged at default level")
			mc.AssertExpectations(t)
		})
	}
}

func TestAllowlistExpiryRejectedMessage(t *testing.T) {
	assert.Equal(t, "48h", formatTimeout(48*time.Hour))
	assert.Equal(t, "47h45m", formatTimeout(48*time.Hour-15*time.Minute))

	msg := errAllowlistExpiryRejected.Error()
	assert.Contains(t, msg, "max "+formatTimeout(constants.MaxVaultAllowlistDuration))
	assert.Contains(t, msg, "e.g. "+formatTimeout(constants.MaxVaultAllowlistDuration-time.Hour))
}
