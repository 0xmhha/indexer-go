package token

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// transferRecorder records the ERC-20 transfers saved and given to holders.
type transferRecorder struct {
	port.AddressIndexWriter
	port.TokenHolderIndexWriter
	saved, applied []*port.ERC20Transfer
	port.Reader
	correct common.Address // reported as corrected for each transfer of it
	fail    error          // returned by every holder update
}

func (r *transferRecorder) SaveERC20Transfer(_ context.Context, t *port.ERC20Transfer) error {
	r.saved = append(r.saved, t)
	return nil
}

func (r *transferRecorder) SaveERC721Transfer(context.Context, *port.ERC721Transfer) error {
	return nil
}

func (r *transferRecorder) ProcessERC20TransferForHolders(ctx context.Context, t *port.ERC20Transfer) error {
	r.applied = append(r.applied, t)
	if t.ContractAddress == r.correct {
		port.BoundTokenBalance(ctx, t.ContractAddress, big.NewInt(-1))
	}
	return r.fail
}

var (
	holderTokenA = common.HexToAddress("0x7001")
	holderTokenB = common.HexToAddress("0x7002")
	nativeCoin   = common.HexToAddress("0x1000")
	holderView   = common.HexToAddress("0x3600")
)

func holdersBlock(indices ...uint) *feature.Block {
	transfer := func(token common.Address, index uint, topics ...common.Hash) *model.Log {
		return &model.Log{Address: token, BlockNumber: 3, Index: index, TxHash: common.Hash{1},
			Topics: append([]common.Hash{common.HexToHash(port.ERC20TransferTopic), {}, {0: 0, 31: 9}}, topics...),
			Data:   common.BigToHash(big.NewInt(int64(index) + 1)).Bytes()}
	}
	return &feature.Block{Model: &model.Block{Number: 3, Time: 30}, Receipts: []*model.Receipt{
		{Logs: []*model.Log{transfer(holderTokenA, indices[0]), transfer(holderTokenA, indices[1], common.Hash{31: 1})}},
		{Logs: []*model.Log{transfer(nativeCoin, indices[2]), transfer(holderTokenB, indices[3])}},
	}}
}

// token.holders takes the transfers token.transfers handed over, and reads
// the same ones from the logs when it was handed none.
func TestHoldersInput(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		indices    []uint
		otherBlock bool // the last log names another block
		handed     bool
	}{
		"handed over":     {indices: []uint{0, 1, 2, 3}, handed: true},
		"index not after": {indices: []uint{0, 1, 2, 0}},
		"other block":     {indices: []uint{0, 1, 2, 3}, otherBlock: true},
	} {
		t.Run(name, func(t *testing.T) {
			block := func() *feature.Block {
				b := holdersBlock(tc.indices...)
				if tc.otherBlock {
					b.Receipts[1].Logs[1].BlockNumber = 2
				}
				return b
			}
			r := &transferRecorder{}
			b := block()
			require.NoError(t, (&transfers{w: r, excluded: &nativeCoin}).HandleBlock(ctx, b))
			require.Len(t, r.saved, 2, "ERC-721 and native coin logs are no ERC-20 transfers")
			handed, ok := feature.GetArtifact(b, TransfersKey)
			assert.Equal(t, tc.handed, ok)
			if ok {
				assert.Equal(t, r.saved, handed)
			}
			h := &holders{w: r, excluded: &nativeCoin}
			require.NoError(t, h.HandleBlock(ctx, b))
			assert.Equal(t, r.saved, r.applied)

			r.applied = nil
			require.NoError(t, h.HandleBlock(ctx, block())) // alone, as in a backfill
			assert.Equal(t, r.saved, r.applied)
		})
	}
}

// holdersProfile has a native coin contract on every chain and, on chain 7,
// defines holderTokenB and a token that shows the native balance.
type holdersProfile struct{ chains.Profile }

func (holdersProfile) NativeCoinContract() (common.Address, bool) { return nativeCoin, true }

func (holdersProfile) KnownTokens(chainID uint64) map[common.Address]chains.KnownToken {
	if chainID != 7 {
		return nil
	}
	return map[common.Address]chains.KnownToken{holderTokenB: {}, holderView: {NativeView: true}}
}

type holdersRegistrar struct {
	feature.Registrar
	deps    feature.Deps
	handler feature.BlockHandler
}

func (r *holdersRegistrar) Deps() feature.Deps             { return r.deps }
func (r *holdersRegistrar) OnBlock(h feature.BlockHandler) { r.handler = h }

// registerHolders returns the handler token.holders registers on chain 7.
func registerHolders(t *testing.T, w *transferRecorder) feature.BlockHandler {
	t.Helper()
	r := &holdersRegistrar{deps: feature.Deps{Storage: w, Profile: holdersProfile{}, ChainID: 7}}
	require.NoError(t, holdersFeature{}.Register(r))
	return r.handler
}

// A token that shows the native balance is left out: native value moves and
// gas change it without a Transfer event of its own.
func TestHoldersLeaveOutNativeViews(t *testing.T) {
	ctx := context.Background()
	block := func() *feature.Block {
		b := holdersBlock(0, 1, 2, 3)
		view := *b.Receipts[0].Logs[0]
		view.Address, view.Index = holderView, 4
		b.Receipts = append(b.Receipts, &model.Receipt{Logs: []*model.Log{&view}})
		return b
	}
	tokens := func(transfers []*port.ERC20Transfer) (out []common.Address) {
		for _, tr := range transfers {
			out = append(out, tr.ContractAddress)
		}
		return out
	}
	w := &transferRecorder{}
	h := registerHolders(t, w)

	require.NoError(t, h.HandleBlock(ctx, block())) // alone, as in a backfill
	assert.Equal(t, []common.Address{holderTokenA, holderTokenB}, tokens(w.applied))

	w.applied = nil
	b := block()
	require.NoError(t, (&transfers{w: w, excluded: &nativeCoin}).HandleBlock(ctx, b))
	require.NoError(t, h.HandleBlock(ctx, b))
	assert.Len(t, w.saved, 3, "token.transfers keeps the view's transfer")
	assert.Equal(t, []common.Address{holderTokenA, holderTokenB}, tokens(w.applied))
}

func TestHoldersReportStorageErrors(t *testing.T) {
	failure := errors.New("write failed")
	h := registerHolders(t, &transferRecorder{fail: failure})
	assert.ErrorIs(t, h.HandleBlock(context.Background(), holdersBlock(0, 1, 2, 3)), failure)
}

// Corrections are counted apart for the tokens the chain profile defines.
func TestHolderCorrectionsCounted(t *testing.T) {
	count := func(known string) float64 { return testutil.ToFloat64(holderCorrections.WithLabelValues(known)) }
	known, other := count("true"), count("false")
	for _, token := range []common.Address{holderTokenA, holderTokenB, holderTokenB} {
		h := registerHolders(t, &transferRecorder{correct: token})
		require.NoError(t, h.HandleBlock(context.Background(), holdersBlock(0, 1, 2, 3)))
	}
	assert.Equal(t, 2.0, count("true")-known)
	assert.Equal(t, 1.0, count("false")-other)
}

func TestHoldersIsOptIn(t *testing.T) {
	assert.NotContains(t, feature.Defaults(), HoldersName)
	assert.False(t, feature.IsOrderIndependent(HoldersName))
	assert.False(t, feature.IsLogsOnly(HoldersName))
	_, err := feature.Resolve([]string{HoldersName})
	assert.ErrorContains(t, err, TransfersName)
}

// A nil report asks for no reports.
func TestWithHolderCorrectionsNil(t *testing.T) {
	ctx := port.WithHolderCorrections(context.Background(), nil)
	balance := big.NewInt(-1)
	assert.NotPanics(t, func() { port.BoundTokenBalance(ctx, common.Address{1}, balance) })
	assert.Zero(t, balance.Sign())
}
