package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/internal/features/balance"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var (
	changed   = common.HexToAddress("0x00000000000000000000000000000000000000d1")
	untouched = common.HexToAddress("0x00000000000000000000000000000000000000d2")
)

// balanceStore holds the blocks first to last and the balance feature
// complete, with no balance recorded.
func balanceStore(t *testing.T, first, last uint64) *storage.PebbleStorage {
	t.Helper()
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	for n := first; n <= last; n++ {
		require.NoError(t, st.SetBlock(ctx, &model.Block{Number: n, Hash: common.Hash{byte(n + 1)}, Time: n}))
		require.NoError(t, st.SetLatestHeight(ctx, n))
	}
	require.NoError(t, st.SetFeatureState(ctx, balance.Name, port.FeatureState{Active: true}))
	return st
}

// record writes what the balance feature writes for an account first changed
// in block n: the balance before the block, then the change.
func record(t *testing.T, st *storage.PebbleStorage, n uint64, before int64, deltas ...int64) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, st.SetBalance(ctx, changed, n, big.NewInt(before)))
	for _, d := range deltas {
		require.NoError(t, st.UpdateBalance(ctx, changed, n, big.NewInt(d), common.Hash{0xee}))
	}
}

// version1 answers one call on the version 1 path.
func version1(t *testing.T, s *Server, method, params string) (json.RawMessage, *Error) {
	t.Helper()
	w := serve(s, context.Background(), rpcCall(method, params))
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	return resp.Result, resp.Error
}

// balanceOf asks both methods, eth_getBalance on both versions, and requires
// them to agree. block is the JSON of
// the block param; "" leaves it out, which only idx_getBalance allows.
func balanceOf(t *testing.T, s *Server, addr common.Address, block string) (string, *Error) {
	t.Helper()
	ethParams, idxParams := fmt.Sprintf(`[%q,%s]`, addr.Hex(), block), fmt.Sprintf(`{"address":%q,"block":%s}`, addr.Hex(), block)
	if block == "" {
		ethParams, idxParams = fmt.Sprintf(`[%q,"latest"]`, addr.Hex()), fmt.Sprintf(`{"address":%q}`, addr.Hex())
	}
	eth, ethErr := idxCall(t, s, "eth_getBalance", ethParams)
	first, firstErr := version1(t, s, "eth_getBalance", ethParams)
	require.Equal(t, ethErr, firstErr, "version 1, block %s", block)
	require.Equal(t, string(eth), string(first), "version 1, block %s", block)
	idx, idxErr := idxCall(t, s, "idx_getBalance", idxParams)
	require.Equal(t, ethErr, idxErr, "block %s", block)
	if ethErr != nil {
		return "", ethErr
	}
	var answer struct{ Address, Balance, BlockNumber, BlockHash string }
	require.NoError(t, json.Unmarshal(idx, &answer))
	var quantity string
	require.NoError(t, json.Unmarshal(eth, &quantity))
	require.Equal(t, quantity, answer.Balance, "block %s", block)
	require.Equal(t, LowerAddress(addr), answer.Address)
	require.NotEmpty(t, answer.BlockNumber)
	require.Len(t, answer.BlockHash, 66)
	return quantity, nil
}

func requireBalance(t *testing.T, s *Server, addr common.Address, block, want string) {
	t.Helper()
	got, rpcErr := balanceOf(t, s, addr, block)
	require.Nil(t, rpcErr, "block %s", block)
	assert.Equal(t, want, got, "block %s", block)
}

func requireRefused(t *testing.T, s *Server, addr common.Address, block string, code int, message string) {
	t.Helper()
	got, rpcErr := balanceOf(t, s, addr, block)
	require.NotNil(t, rpcErr, "block %s answered %s", block, got)
	assert.Equal(t, code, rpcErr.Code, "block %s", block)
	assert.Equal(t, message, rpcErr.Message, "block %s", block)
}

const msgNoBalance = "balance not available"

func TestBalanceBlockZeroIsNotLatest(t *testing.T) {
	st := balanceStore(t, 0, 3)
	record(t, st, 0, 50, 2, 3)
	require.NoError(t, st.UpdateBalance(context.Background(), changed, 2, big.NewInt(10), common.Hash{2}))
	s := idxServer(t, st)
	requireBalance(t, s, changed, `"earliest"`, "0x37")
	requireBalance(t, s, changed, `"0x0"`, "0x37")
	requireBalance(t, s, changed, `"0x1"`, "0x37")
	requireBalance(t, s, changed, `"latest"`, "0x41")
	requireBalance(t, s, changed, ``, "0x41")
}

// Below its first change an account had the balance read before that change.
func TestBalanceBelowTheFirstRecord(t *testing.T) {
	st := balanceStore(t, 0, 5)
	record(t, st, 3, 100, -40)
	s := idxServer(t, st)
	for _, block := range []string{`"earliest"`, `"0x1"`, `"0x2"`} {
		requireBalance(t, s, changed, block, "0x64")
	}
	requireBalance(t, s, changed, `"0x3"`, "0x3c")
	requireBalance(t, s, changed, `"0x5"`, "0x3c")
}

type countingSource struct{ calls int }

func (c *countingSource) BalanceAt(context.Context, common.Address, *big.Int) (*big.Int, error) {
	c.calls++
	return big.NewInt(7), nil
}

// An account no indexed block changed has no stored balance, also where the
// store would look up its genesis allocation on the node.
func TestBalanceOfAnUntouchedAccount(t *testing.T) {
	st := balanceStore(t, 0, 3)
	source := &countingSource{}
	st.SetGenesisBalanceResolver(source)
	core, logs := observer.New(zapcore.DebugLevel)
	s := NewServer(st, zap.New(core))
	t.Cleanup(s.Close)
	for _, block := range []string{`"earliest"`, `"0x2"`, `"latest"`} {
		_, rpcErr := balanceOf(t, s, untouched, block)
		require.NotNil(t, rpcErr, block)
		assert.Equal(t, &Error{Code: -32000, Message: msgNoBalance}, rpcErr, block)
	}
	assert.Zero(t, source.calls)
	assert.Zero(t, logs.FilterLevelExact(zapcore.ErrorLevel).Len(), "no failure is logged")
}

func TestBalanceHeights(t *testing.T) {
	st := balanceStore(t, 10, 12)
	record(t, st, 11, 9, 1)
	s := idxServer(t, st)
	for _, block := range []string{`"earliest"`, `"0x5"`, `"0x9"`, `"0xd"`} {
		requireRefused(t, s, changed, block, -32000, msgBlockNotFound)
		requireRefused(t, s, untouched, block, -32000, msgBlockNotFound)
	}
	requireBalance(t, s, changed, `"0xa"`, "0x9")
	requireBalance(t, s, changed, `"0xc"`, "0xa")

	empty, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = empty.Close() })
	for _, block := range []string{`"latest"`, `"earliest"`} {
		requireRefused(t, idxServer(t, empty), changed, block, -32000, msgBlockNotFound)
	}
}

func TestBalanceParams(t *testing.T) {
	st := balanceStore(t, 0, 1)
	s := idxServer(t, st)
	addr := changed.Hex()
	for _, block := range []string{`"pending"`, `"safe"`, `"finalized"`, `{"blockNumber":"0x1"}`, `{"blockHash":"0x1"}`, `1`, `"1"`, `""`} {
		for method, params := range map[string]string{
			"eth_getBalance": fmt.Sprintf(`[%q,%s]`, addr, block),
			"idx_getBalance": fmt.Sprintf(`{"address":%q,"block":%s}`, addr, block),
		} {
			_, rpcErr := idxCall(t, s, method, params)
			require.NotNil(t, rpcErr, "%s %s", method, block)
			assert.Equal(t, InvalidParams, rpcErr.Code, "%s %s", method, block)
		}
	}
	for _, block := range []string{`"pending"`, `{"blockNumber":"0x1"}`} {
		_, rpcErr := idxCall(t, s, "eth_getBalance", fmt.Sprintf(`[%q,%s]`, addr, block))
		require.NotNil(t, rpcErr)
		assert.Contains(t, rpcErr.Data, "latest", block)
		assert.Contains(t, rpcErr.Data, "earliest", block)
	}
	for _, params := range []string{`[]`, fmt.Sprintf(`[%q]`, addr), `["0x1","latest"]`, fmt.Sprintf(`[%q,null]`, addr), fmt.Sprintf(`[%q,"latest",1]`, addr)} {
		_, rpcErr := idxCall(t, s, "eth_getBalance", params)
		require.NotNil(t, rpcErr, params)
		assert.Equal(t, InvalidParams, rpcErr.Code, params)
	}
	// Version 1 serves eth_getBalance only.
	_, rpcErr := version1(t, s, "idx_getBalance", fmt.Sprintf(`{"address":%q}`, addr))
	require.NotNil(t, rpcErr)
	assert.Equal(t, MethodNotFound, rpcErr.Code)
}

func TestBalanceNeedsTheFeature(t *testing.T) {
	for name, state := range map[string]port.FeatureState{
		"off":         {Through: 1},
		"backfilling": {Active: true, Gap: &port.BlockRange{From: 0, To: 1}},
	} {
		st := balanceStore(t, 0, 3)
		record(t, st, 1, 5, 1)
		require.NoError(t, st.SetFeatureState(context.Background(), balance.Name, state))
		_, rpcErr := balanceOf(t, idxServer(t, st), changed, `"latest"`)
		require.NotNil(t, rpcErr, name)
		assert.Equal(t, IndexIncomplete, rpcErr.Code, name)
		assert.Equal(t, map[string]interface{}{"feature": balance.Name}, rpcErr.Data, name)
	}
}

// rolledBack is a store whose balance records change while a balance is read:
// each read of the balance at a height runs during first.
type rolledBack struct {
	*storage.PebbleStorage
	first  func() []port.BalanceSnapshot // what the history starts with now
	during func()
}

func (s *rolledBack) GetBalanceHistory(context.Context, common.Address, uint64, uint64, port.Page) ([]port.BalanceSnapshot, string, error) {
	return s.first(), "", nil
}

func (s *rolledBack) GetAddressBalance(context.Context, common.Address, uint64) (*big.Int, error) {
	s.during()
	return big.NewInt(99), nil
}

// A rollback between the two reads would leave the second to the genesis
// lookup: the first record is read again and the answer made once more.
func TestBalanceRecordsRemovedBetweenReads(t *testing.T) {
	entry := func(balance int64) []port.BalanceSnapshot {
		return []port.BalanceSnapshot{{BlockNumber: 1, Balance: big.NewInt(balance), Delta: big.NewInt(balance)}}
	}
	run := func(changes [][]port.BalanceSnapshot) (string, *Error) {
		current, reads := entry(5), 0
		st := &rolledBack{PebbleStorage: balanceStore(t, 0, 3)}
		st.first = func() []port.BalanceSnapshot { return current }
		st.during = func() {
			if reads < len(changes) {
				current = changes[reads]
			}
			reads++
		}
		result, rpcErr := idxCall(t, idxServer(t, st), "eth_getBalance", fmt.Sprintf(`[%q,"0x2"]`, changed.Hex()))
		return string(result), rpcErr
	}

	result, rpcErr := run([][]port.BalanceSnapshot{entry(6)})
	require.Nil(t, rpcErr)
	assert.JSONEq(t, `"0x63"`, result, "the second try reads an unchanged record")

	_, rpcErr = run([][]port.BalanceSnapshot{nil})
	require.NotNil(t, rpcErr)
	assert.Equal(t, msgNoBalance, rpcErr.Message, "the record is gone")

	_, rpcErr = run([][]port.BalanceSnapshot{entry(6), entry(7)})
	require.NotNil(t, rpcErr)
	assert.Equal(t, InternalError, rpcErr.Code)
	assert.Equal(t, "internal error", rpcErr.Data)
}

// reorganized is a store whose block at a height is replaced while the balance
// is read.
type reorganized struct {
	*storage.PebbleStorage
	replace func()
}

func (s reorganized) GetAddressBalance(ctx context.Context, addr common.Address, height uint64) (*big.Int, error) {
	s.replace()
	return s.PebbleStorage.GetAddressBalance(ctx, addr, height)
}

func TestBalanceNamesTheBlockItWasReadAt(t *testing.T) {
	st := balanceStore(t, 0, 3)
	record(t, st, 1, 5, 1)
	params := fmt.Sprintf(`{"address":%q,"block":"0x2"}`, changed.Hex())
	replacements := 0
	replace := func(limit int) func() {
		return func() {
			if replacements < limit {
				replacements++
				require.NoError(t, st.SetBlock(context.Background(), &model.Block{Number: 2, Hash: common.Hash{0xf0, byte(replacements)}}))
			}
		}
	}
	answer := idxResult(t, idxServer(t, reorganized{st, replace(1)}), "idx_getBalance", params)
	assert.Contains(t, answer, common.Hash{0xf0, 1}.Hex())

	// Every read from here replaces the block again.
	_, rpcErr := idxCall(t, idxServer(t, reorganized{st, replace(100)}), "idx_getBalance", params)
	require.NotNil(t, rpcErr)
	assert.Equal(t, InternalError, rpcErr.Code)
}

type slowBalance struct{ *storage.PebbleStorage }

func (slowBalance) GetAddressBalance(ctx context.Context, _ common.Address, _ uint64) (*big.Int, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestBalanceOverTheTimeLimit(t *testing.T) {
	st := balanceStore(t, 0, 2)
	record(t, st, 1, 5, 1)
	s := idxServer(t, slowBalance{st})
	s.SetMaxExecutionTime(50 * time.Millisecond)
	_, rpcErr := idxCall(t, s, "eth_getBalance", fmt.Sprintf(`[%q,"latest"]`, changed.Hex()))
	require.NotNil(t, rpcErr)
	assert.Equal(t, RequestTimeout, rpcErr.Code)
}

// executionBalances is a store in execution mode with the anchor and visible
// heights of control. An account it covers holds 1000 plus the height.
type executionBalances struct {
	*storage.PebbleStorage
	t       *testing.T
	control port.ExecutionControl
	full    bool // the state is complete, so an account with no change is zero
	err     error
}

func (executionBalances) ExecutionSnapshotsEnabled() bool { return true }

func (s executionBalances) ExecutionStatus(context.Context) (port.ExecutionControl, error) {
	return s.control, s.err
}

func (s executionBalances) ExecutionAccountAt(_ context.Context, addr execwire.Address, height uint64) (execwire.Account, error) {
	require.True(s.t, height >= s.control.Anchor.Height && height <= s.control.Visible.Height, "height %d is not covered", height)
	var a execwire.Account
	switch {
	case common.Address(addr) == changed:
		a.Exists = true
		new(big.Int).SetUint64(1000 + height).FillBytes(a.Balance[:])
	case !s.full:
		return a, port.ErrExecutionCoverage
	}
	return a, nil
}

func (s executionBalances) GetAddressBalance(context.Context, common.Address, uint64) (*big.Int, error) {
	s.t.Error("GetAddressBalance reads 0 as latest and is not asked in execution mode")
	return new(big.Int), nil
}

func execution(t *testing.T, anchor, visible uint64) executionBalances {
	t.Helper()
	// Blocks 0 to 9 are stored; the state is visible up to visible.
	return executionBalances{PebbleStorage: balanceStore(t, 0, 9), t: t, control: port.ExecutionControl{
		ExecutionConfig: port.ExecutionConfig{Anchor: execwire.Ref{Height: anchor}},
		Visible:         execwire.Ref{Height: visible}, BaselineReady: true,
	}}
}

func TestBalanceInExecutionMode(t *testing.T) {
	st := execution(t, 3, 7)
	require.NoError(t, st.SetFeatureState(context.Background(), balance.Name, port.FeatureState{}))
	s := idxServer(t, st)
	requireBalance(t, s, changed, `"0x3"`, "0x3eb")
	requireBalance(t, s, changed, `"0x5"`, "0x3ed")
	requireBalance(t, s, changed, `"0x7"`, "0x3ef")
	requireBalance(t, s, changed, `"latest"`, "0x3ef")
	requireRefused(t, s, changed, `"0x8"`, -32000, msgBlockNotFound)
	requireRefused(t, s, changed, `"0x64"`, -32000, msgBlockNotFound)
	requireRefused(t, s, changed, `"0x2"`, -32000, msgNoBalance)
	requireRefused(t, s, changed, `"earliest"`, -32000, msgNoBalance)
	requireRefused(t, s, untouched, `"0x5"`, -32000, msgNoBalance)

	fromZero := idxServer(t, execution(t, 0, 7))
	requireBalance(t, fromZero, changed, `"earliest"`, "0x3e8")
	requireBalance(t, fromZero, changed, `"latest"`, "0x3ef")

	full := execution(t, 3, 7)
	full.full = true
	requireBalance(t, idxServer(t, full), untouched, `"0x5"`, "0x0")
}

func TestBalanceWhenTheExecutionStateCannotBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*executionBalances)
		code   int
	}{
		"rewinding":     {func(s *executionBalances) { s.control.Rewinding = true }, SnapshotUnavailable},
		"reorg pending": {func(s *executionBalances) { s.control.ReorgPending = true }, SnapshotUnavailable},
		"maintenance":   {func(s *executionBalances) { s.control.Maintenance = true }, SnapshotUnavailable},
		"uninitialized": {func(s *executionBalances) { s.err = port.ErrExecutionUninitialized }, SnapshotUnavailable},
		"no baseline":   {func(s *executionBalances) { s.control.BaselineReady = false }, IndexIncomplete},
	} {
		st := execution(t, 3, 7)
		tc.change(&st)
		_, rpcErr := balanceOf(t, idxServer(t, st), changed, `"0x5"`)
		require.NotNil(t, rpcErr, name)
		assert.Equal(t, tc.code, rpcErr.Code, name)
	}
}

// heightReads records the heights balances are read at.
type heightReads struct {
	*storage.PebbleStorage
	heights *[]uint64
}

func (s heightReads) GetAddressBalance(ctx context.Context, addr common.Address, height uint64) (*big.Int, error) {
	*s.heights = append(*s.heights, height)
	return s.PebbleStorage.GetAddressBalance(ctx, addr, height)
}

// A read by height costs every record of the account up to it, so the latest
// balance is not read by height, however the latest block is named.
func TestBalanceOfTheLatestBlockIsNotReadByHeight(t *testing.T) {
	for _, latest := range []uint64{0, 3} {
		st := balanceStore(t, 0, latest)
		record(t, st, 0, 50, 2)
		var heights []uint64
		s := idxServer(t, heightReads{st, &heights})
		requireBalance(t, s, changed, `"latest"`, "0x34")
		requireBalance(t, s, changed, fmt.Sprintf(`"0x%x"`, latest), "0x34")
		require.NotEmpty(t, heights)
		for _, h := range heights {
			assert.Zero(t, h, "latest %d", latest)
		}
	}
}

// writtenDuringRead is a store that is written to after the first balance read
// and before its value is returned.
type writtenDuringRead struct {
	*storage.PebbleStorage
	write func()
	done  *bool
}

func (s writtenDuringRead) GetAddressBalance(ctx context.Context, addr common.Address, height uint64) (*big.Int, error) {
	balance, err := s.PebbleStorage.GetAddressBalance(ctx, addr, height)
	if !*s.done {
		*s.done = true
		s.write()
	}
	return balance, err
}

// A block rolled back and indexed again while its balance is read: the value of
// the removed block is not answered.
func TestBalanceOfABlockReplacedWhileRead(t *testing.T) {
	ctx := context.Background()
	for _, method := range []string{"eth_getBalance", "idx_getBalance"} {
		for _, block := range []string{"0x2", "0x3", "latest"} {
			st := balanceStore(t, 0, 3)
			record(t, st, 1, 5, 1)
			replaced := writtenDuringRead{PebbleStorage: st, done: new(bool), write: func() {
				n := uint64(2)
				if block != "0x2" {
					n = 3
				}
				require.NoError(t, st.SetBlock(ctx, &model.Block{Number: n, Hash: common.Hash{0xf0}}))
				require.NoError(t, st.UpdateBalance(ctx, changed, n, big.NewInt(10), common.Hash{2}))
			}}
			params := fmt.Sprintf(`[%q,%q]`, changed.Hex(), block)
			if method == "idx_getBalance" {
				params = fmt.Sprintf(`{"address":%q,"block":%q}`, changed.Hex(), block)
			}
			assert.Contains(t, idxResult(t, idxServer(t, replaced), method, params), `"0x10"`, "%s %s", method, block)
		}
	}
}

// A new block while the latest balance is read: a number keeps naming its own
// block, and latest names the new one.
func TestBalanceWhenABlockArrivesDuringTheRead(t *testing.T) {
	ctx := context.Background()
	for block, want := range map[string]string{"0x3": "0x6", "latest": "0x10"} {
		st := balanceStore(t, 0, 3)
		record(t, st, 1, 5, 1)
		advanced := writtenDuringRead{PebbleStorage: st, done: new(bool), write: func() {
			require.NoError(t, st.SetBlock(ctx, &model.Block{Number: 4, Hash: common.Hash{5}}))
			require.NoError(t, st.UpdateBalance(ctx, changed, 4, big.NewInt(10), common.Hash{2}))
			require.NoError(t, st.SetLatestHeight(ctx, 4))
		}}
		got := idxResult(t, idxServer(t, advanced), "eth_getBalance", fmt.Sprintf(`[%q,%q]`, changed.Hex(), block))
		assert.JSONEq(t, `"`+want+`"`, got, block)
	}
}

func TestBalanceOfBlockZeroWithManyRecords(t *testing.T) {
	st := balanceStore(t, 0, 2)
	deltas := make([]int64, 2*blockZeroPage+5)
	for i := range deltas {
		deltas[i] = 1
	}
	record(t, st, 0, 50, deltas...)
	require.NoError(t, st.UpdateBalance(context.Background(), changed, 2, big.NewInt(1000), common.Hash{2}))
	requireBalance(t, idxServer(t, st), changed, `"earliest"`, fmt.Sprintf("0x%x", 50+len(deltas)))
}
