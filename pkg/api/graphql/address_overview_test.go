package graphql

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func (s *callCountStore) GetAddressBalance(ctx context.Context, a common.Address, n uint64) (*big.Int, error) {
	s.count("GetAddressBalance")
	return s.PebbleStorage.GetAddressBalance(ctx, a, n)
}

func (s *callCountStore) GetTransactionsByAddress(ctx context.Context, a common.Address, p port.Page) ([]common.Hash, string, error) {
	s.count("GetTransactionsByAddress")
	return s.PebbleStorage.GetTransactionsByAddress(ctx, a, p)
}

func (s *callCountStore) GetContractCreation(ctx context.Context, a common.Address) (*port.ContractCreation, error) {
	s.count("GetContractCreation")
	return s.PebbleStorage.GetContractCreation(ctx, a)
}

func (s *callCountStore) GetInternalTransactionsByAddress(ctx context.Context, a common.Address, from bool, p port.Page) ([]*port.InternalTransaction, string, error) {
	s.count("GetInternalTransactionsByAddress")
	return s.PebbleStorage.GetInternalTransactionsByAddress(ctx, a, from, p)
}

func (s *callCountStore) GetERC20TransfersByAddress(ctx context.Context, a common.Address, from bool, p port.Page) ([]*port.ERC20Transfer, string, error) {
	s.count("GetERC20TransfersByAddress")
	return s.PebbleStorage.GetERC20TransfersByAddress(ctx, a, from, p)
}

func (s *callCountStore) GetContractVerification(ctx context.Context, a common.Address) (*port.ContractVerification, error) {
	s.count("GetContractVerification")
	return s.PebbleStorage.GetContractVerification(ctx, a)
}

func (s *callCountStore) GetTokenMetadata(ctx context.Context, a common.Address) (*port.TokenMetadata, error) {
	s.count("GetTokenMetadata")
	return s.PebbleStorage.GetTokenMetadata(ctx, a)
}

// TestAddressOverviewReadsOnlySelectedFields: a field that is not selected
// costs no store call.
func TestAddressOverviewReadsOnlySelectedFields(t *testing.T) {
	c := newLoaderChain(t, 2)
	query := func(fields string) map[string]int {
		c.store.reset()
		res := c.handler.Execute(context.Background(), `{ addressOverview(address: "`+loaderSender.Hex()+`") { `+fields+` } }`, nil)
		require.Empty(t, res.Errors)
		return c.store.reads()
	}

	assert.Empty(t, query("address"))
	assert.Equal(t, map[string]int{"GetAddressBalance": 1}, query("address balance"))
	assert.Equal(t, map[string]int{"GetTransactionsByAddress": 1}, query("transactionCount sentCount receivedCount firstSeen lastSeen"))
	assert.Equal(t, map[string]int{"GetTokenMetadata": 1}, query("isToken tokenMetadata { address }"))
	assert.Equal(t, map[string]int{"GetContractCreation": 1}, query("isContract contractInfo { creator }"))
	assert.Equal(t, map[string]int{"GetContractVerification": 1}, query("verificationInfo { name }"))
}

// TestAddressOverviewAliasesReadOnce: the same field twice under one overview
// reads once.
func TestAddressOverviewAliasesReadOnce(t *testing.T) {
	c := newLoaderChain(t, 2)
	res := c.handler.Execute(context.Background(), `{ addressOverview(address: "`+loaderSender.Hex()+`") {
		a: balance b: balance c: erc20TokenCount d: erc20TokenCount
		e: verificationInfo { name } f: verificationInfo { name } g: transactionCount h: transactionCount } }`, nil)
	require.Empty(t, res.Errors)
	assert.Equal(t, map[string]int{
		"GetAddressBalance": 1, "GetERC20TransfersByAddress": 2, "GetContractVerification": 1, "GetTransactionsByAddress": 1,
	}, c.store.reads())
}

// TestAddressOverviewValues pins the values of a full selection.
func TestAddressOverviewValues(t *testing.T) {
	c := newLoaderChain(t, 2)
	out, err := c.handler.ExecuteQueryJSON(`{ addressOverview(address: "`+loaderSender.Hex()+`") {
		address isContract balance transactionCount sentCount receivedCount internalTxCount
		erc20TokenCount erc721TokenCount contractInfo { creator } verificationInfo { name } firstSeen lastSeen
		currentBalance nonce isToken tokenMetadata { address } hasDelegation delegationTarget
		asAuthorityCount asTargetCount } }`, nil)
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":{"addressOverview":{
		"address":"`+loaderSender.Hex()+`","isContract":false,"balance":"0","transactionCount":4,"sentCount":4,"receivedCount":0,
		"internalTxCount":0,"erc20TokenCount":0,"erc721TokenCount":0,"contractInfo":null,"verificationInfo":null,
		"firstSeen":"1001","lastSeen":"1002","currentBalance":null,"nonce":null,"isToken":false,"tokenMetadata":null,
		"hasDelegation":false,"delegationTarget":null,"asAuthorityCount":0,"asTargetCount":0}}}`, string(out))
}
