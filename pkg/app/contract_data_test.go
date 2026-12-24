package app

import (
	"bytes"
	"context"
	"math/big"
	"path/filepath"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/features/token"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// abiBytes is the ABI encoding of a string result holding exactly s.
func abiBytes(s string) []byte {
	out := append(common.LeftPadBytes([]byte{32}, 32), common.LeftPadBytes(big.NewInt(int64(len(s))).Bytes(), 32)...)
	return append(out, common.RightPadBytes([]byte(s), (len(s)+31)/32*32)...)
}

// A contract chooses the bytes of its name and symbol. Bytes that are not
// text must not keep the block that creates the contract from being indexed,
// and both drivers must store the same text.
func TestTokenTextOfAnyBytesIsIndexed(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"text", "Test 토큰", "Test 토큰"},
		{"zero byte", "Te\x00st", "Test"},
		{"trailing zero bytes", "Test\x00\x00", "Test"},
		{"invalid UTF-8", "Te\xffst", "Te\uFFFDst"},
		{"cut character", "Test \xed\x86", "Test \uFFFD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := testchain.BuildDefault()
			sc.Chain.SetContract(sc.ERC20, testchain.ContractMock{
				"06fdde03": abiBytes(tc.text),
				"95d89b41": abiBytes(tc.text),
				"313ce567": common.LeftPadBytes([]byte{18}, 32),
				"18160ddd": common.LeftPadBytes([]byte{1}, 32),
			})
			srv := testchain.NewServer(sc.Chain)
			t.Cleanup(srv.Close)
			app, err := startStateApp(t, srv, filepath.Join(t.TempDir(), "db"), false, func(*config.Config) {})
			require.NoError(t, err)
			t.Cleanup(app.Shutdown)
			ctx := context.Background()
			require.NoError(t, app.fetcher.FetchRange(ctx, 0, 2))

			got, err := app.storage.(port.TokenMetadataReader).GetTokenMetadata(ctx, sc.ERC20)
			require.NoError(t, err)
			require.Equal(t, tc.want, got.Name)
			require.Equal(t, tc.want, got.Symbol)
		})
	}
}

// moreThanAWord is a uint256 of 7 followed by more bytes than a PostgreSQL
// numeric holds as one number.
func moreThanAWord() []byte {
	return append(common.LeftPadBytes([]byte{7}, 32), bytes.Repeat([]byte{0xff}, 60_000)...)
}

// The value of a uint256 result or of a Transfer log is its first word, also
// when a contract puts more bytes after it.
func TestTokenValuesAreOneWord(t *testing.T) {
	sc := testchain.BuildDefault()
	sc.Chain.SetContract(sc.ERC20, testchain.ContractMock{
		"06fdde03": abiBytes("Test"),
		"95d89b41": abiBytes("T"),
		"313ce567": common.LeftPadBytes([]byte{18}, 32),
		"18160ddd": moreThanAWord(),
	})
	from, to := sc.Accounts[0], sc.Accounts[1].Address
	emitter := common.HexToAddress("0x00000000000000000000000000000000000EE001")
	head := sc.Chain.Head() + 1
	sc.Chain.AddBlock(testchain.TxSpec{
		From: from, Tx: &types.LegacyTx{To: &emitter, Gas: 2_000_000, GasPrice: big.NewInt(2_000_000_000)}, GasUsed: 1_000_000,
		Logs: []*types.Log{{
			Address: emitter,
			Topics:  []common.Hash{common.HexToHash(port.ERC20TransferTopic), common.BytesToHash(from.Address.Bytes()), common.BytesToHash(to.Bytes())},
			Data:    moreThanAWord(),
		}},
	})
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	app, err := startStateApp(t, srv, filepath.Join(t.TempDir(), "db"), false, func(cfg *config.Config) {
		on := true
		cfg.Features[token.TransfersName] = config.FeatureConfig{Enabled: &on}
	})
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	ctx := context.Background()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, head))

	md, err := app.storage.(port.TokenMetadataReader).GetTokenMetadata(ctx, sc.ERC20)
	require.NoError(t, err)
	require.Equal(t, big.NewInt(7), md.TotalSupply)
	transfers, _, err := app.storage.(port.AddressIndexReader).GetERC20TransfersByToken(ctx, emitter, port.FirstPage(10))
	require.NoError(t, err)
	require.Len(t, transfers, 1)
	require.Equal(t, big.NewInt(7), transfers[0].Value)
}
