package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/x/stablenet/consensus"
)

const diskBroke = "disk broke"

// brokenStore fails the reads fail names.
type brokenStore struct {
	*storage.PebbleStorage
	fail *string
	// after runs once a key read or a scan has been done.
	after *func(op string, key []byte)
	// before runs ahead of a scan.
	before *func(op string, key []byte)
}

func (s brokenStore) err(read string) error {
	if *s.fail == read {
		return &port.StoreError{Cause: errors.New(diskBroke)}
	}
	return nil
}

func (s brokenStore) Get(ctx context.Context, key []byte) ([]byte, error) {
	if err := s.err("get"); err != nil {
		return nil, err
	}
	value, err := s.PebbleStorage.Get(ctx, key)
	s.done("get", key)
	return value, err
}

func (s brokenStore) Scan(ctx context.Context, lower, upper []byte, reverse bool, fn func(key, value []byte) bool) error {
	if err := s.err("scan"); err != nil {
		return err
	}
	if *s.before != nil {
		(*s.before)("scan", lower)
	}
	err := s.PebbleStorage.Scan(ctx, lower, upper, reverse, fn)
	s.done("scan", lower)
	return err
}

func (s brokenStore) done(op string, key []byte) {
	if *s.after != nil {
		(*s.after)(op, key)
	}
}

func (s brokenStore) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if err := s.err("block"); err != nil {
		return nil, err
	}
	return s.PebbleStorage.GetBlock(ctx, height)
}

type v2Store struct {
	brokenStore
	wbft   *consensus.Store
	logger *zap.Logger
}

// newV2Store holds blocks from first to last with their extra, and a complete
// stablenet.wbft.
func newV2Store(t *testing.T, first, last uint64) v2Store {
	t.Helper()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	s := v2Store{brokenStore: brokenStore{PebbleStorage: db, fail: new(string), after: new(func(string, []byte)), before: new(func(string, []byte))}, wbft: consensus.NewStore(db, zap.NewNop()), logger: zap.NewNop()}
	for n := first; n <= last; n++ {
		require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: n, Hash: common.Hash{byte(n + 1)}}))
		require.NoError(t, s.wbft.SaveWBFTBlockExtra(t.Context(), &consensus.WBFTBlockExtra{BlockNumber: n, BlockHash: common.Hash{byte(n + 1)}}))
	}
	require.NoError(t, db.SetLatestHeight(t.Context(), last))
	require.NoError(t, db.SetFeatureState(t.Context(), "stablenet.wbft", port.FeatureState{Active: true}))
	return s
}

func (s v2Store) call(t *testing.T, method, params string) (result, code, body string) {
	t.Helper()
	server := jsonrpc.NewServer(s.brokenStore, s.logger)
	defer server.Close()
	w := httptest.NewRecorder()
	server.V2().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/rpc/v2",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`)))
	var answer struct {
		Result json.RawMessage
		Error  *struct{ Code json.Number }
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer), w.Body.String())
	if answer.Error != nil {
		code = answer.Error.Code.String()
	}
	return string(answer.Result), code, w.Body.String()
}

const zeroAddress = `"0x0000000000000000000000000000000000000000"`

func TestV2ReadFailureIsAnError(t *testing.T) {
	s := newV2Store(t, 0, 3)
	require.NoError(t, s.wbft.SaveEpochInfo(t.Context(), &consensus.EpochInfo{}))
	stats := `{"validatorAddress":` + zeroAddress + `,"fromBlock":"0x0","toBlock":"0x3"}`
	for _, tc := range []struct{ fail, method, params string }{
		{"get", "wbft_getBlockExtra", `{"blockNumber":"0x1"}`},
		{"get", "wbft_getEpoch", `{}`},
		{"get", "wbft_getEpoch", `{"epochNumber":"0x0"}`},
		{"scan", "wbft_getBlockSigners", `{"blockNumber":"0x1"}`},
		{"block", "wbft_getBlockSigners", `{"blockNumber":"0x1"}`},
		{"scan", "wbft_getValidatorSigningStats", stats},
		{"block", "wbft_getValidatorSigningStats", stats},
	} {
		*s.fail = tc.fail
		_, code, body := s.call(t, tc.method, tc.params)
		assert.Equal(t, "-32603", code, "%s %s: %s", tc.fail, tc.method, body)
		assert.NotContains(t, body, diskBroke, tc.method)
	}
}

// TestV2EpochNumbersOfALateStart: an index that began after genesis numbered
// its epochs from a default length, so it does not answer by number.
func TestV2EpochNumbersOfALateStart(t *testing.T) {
	s := newV2Store(t, 15, 25)
	require.NoError(t, s.wbft.SaveEpochInfo(t.Context(), &consensus.EpochInfo{
		EpochNumber: 2, BlockNumber: 20, Candidates: []consensus.Candidate{{Address: common.Address{1}}}, Validators: []uint32{0},
	}))

	result, code, body := s.call(t, "wbft_getEpoch", `{}`)
	require.Empty(t, code, body)
	assert.JSONEq(t, `{"blockNumber":"0x14","validators":[{"address":"0x0100000000000000000000000000000000000000"}],`+
		`"candidates":[{"address":"0x0100000000000000000000000000000000000000","diligence":"0x0"}]}`, result)
	_, code, body = s.call(t, "wbft_getEpoch", `{"epochNumber":"0x2"}`)
	assert.Equal(t, "-32054", code, body)
}

// TestV2BlocksWithoutRecords: a stored block without WBFT data, a block below
// the first stored one and a store without an epoch.
func TestV2BlocksWithoutRecords(t *testing.T) {
	s := newV2Store(t, 15, 17)
	require.NoError(t, s.SetBlock(t.Context(), &model.Block{Number: 18, Hash: common.Hash{19}}))
	require.NoError(t, s.SetLatestHeight(t.Context(), 18))
	for method, params := range map[string]string{
		"wbft_getBlockExtra":   `{"blockNumber":"0x12"}`,
		"wbft_getBlockSigners": `{"blockNumber":"0x10"}`,
		"wbft_getEpoch":        `{}`,
	} {
		result, code, body := s.call(t, method, params)
		require.Empty(t, code, body)
		assert.Equal(t, "null", result, method)
	}
	_, code, body := s.call(t, "wbft_getBlockExtra", `{"blockNumber":"0xe"}`)
	assert.Equal(t, "-32000", code, body)
	_, code, body = s.call(t, "wbft_getValidatorSigningStats", `{"validatorAddress":`+zeroAddress+`,"fromBlock":"0xe","toBlock":"0x10"}`)
	assert.Equal(t, "-32000", code, body)
}

// TestV2EpochThatDoesNotHoldTogether: a validator that names no candidate is
// an error, not a shorter list.
func TestV2EpochThatDoesNotHoldTogether(t *testing.T) {
	s := newV2Store(t, 0, 1)
	require.NoError(t, s.wbft.SaveEpochInfo(t.Context(), &consensus.EpochInfo{Validators: []uint32{1}}))
	_, code, body := s.call(t, "wbft_getEpoch", `{}`)
	assert.Equal(t, "-32603", code, body)
}

var (
	first  = common.HexToAddress("0x00000000000000000000000000000000000000a1")
	second = common.HexToAddress("0x00000000000000000000000000000000000000b2")
)

// signed records what a validator signed of a block.
func (s v2Store) signed(t *testing.T, block uint64, validator common.Address, prepared, committed bool) {
	t.Helper()
	require.NoError(t, s.wbft.UpdateValidatorSigningStats(t.Context(), block, []*consensus.ValidatorSigningActivity{{
		BlockNumber: block, ValidatorAddress: validator, SignedPrepare: prepared, SignedCommit: committed,
	}}))
}

// replace stores block n again under another hash and proposer.
func (s v2Store) replace(t *testing.T, n uint64, hash byte, miner common.Address) {
	t.Helper()
	require.NoError(t, s.SetBlock(t.Context(), &model.Block{Number: n, Hash: common.Hash{hash}, Miner: miner}))
	require.NoError(t, s.wbft.SaveWBFTBlockExtra(t.Context(), &consensus.WBFTBlockExtra{
		BlockNumber: n, BlockHash: common.Hash{hash}, Round: uint32(hash),
	}))
}

// once runs change after the first read of which match reports true.
func (s v2Store) once(match func(op string, key []byte) bool, change func()) {
	*s.after = func(op string, key []byte) {
		if match(op, key) {
			*s.after = nil
			change()
		}
	}
}

func scans(prefix []byte) func(string, []byte) bool {
	return func(op string, key []byte) bool { return op == "scan" && bytes.HasPrefix(key, prefix) }
}

func (s v2Store) answer(t *testing.T, method, params string) string {
	t.Helper()
	result, code, body := s.call(t, method, params)
	require.Empty(t, code, body)
	return result
}

// TestV2StoredRecordsAreAnsweredAsTheyAre compares whole answers over records
// whose members all differ.
func TestV2StoredRecordsAreAnsweredAsTheyAre(t *testing.T) {
	s := newV2Store(t, 0, 4)
	epoch := &consensus.EpochInfo{EpochNumber: 0, BlockNumber: 0,
		Candidates:    []consensus.Candidate{{Address: first, Diligence: 3}, {Address: second, Diligence: 4}},
		Validators:    []uint32{1, 0},
		BLSPublicKeys: [][]byte{{0xb1}, {0xb2}},
	}
	require.NoError(t, s.wbft.SaveEpochInfo(t.Context(), epoch))
	seal := func(b byte) *consensus.WBFTAggregatedSeal {
		return &consensus.WBFTAggregatedSeal{Sealers: []byte{b}, Signature: []byte{b, b}}
	}
	require.NoError(t, s.wbft.SaveWBFTBlockExtra(t.Context(), &consensus.WBFTBlockExtra{
		BlockNumber: 2, BlockHash: common.Hash{3}, Timestamp: 11, Round: 5, PrevRound: 7, GasTip: big.NewInt(9),
		RandaoReveal: []byte{0xee}, PreparedSeal: seal(1), CommittedSeal: seal(2),
		PrevPreparedSeal: seal(3), PrevCommittedSeal: seal(4), EpochInfo: epoch,
	}))
	epochJSON := `{"epochNumber":"0x0","blockNumber":"0x0",
		"validators":[{"address":"0x00000000000000000000000000000000000000b2","blsPublicKey":"0xb1"},
			{"address":"0x00000000000000000000000000000000000000a1","blsPublicKey":"0xb2"}],
		"candidates":[{"address":"0x00000000000000000000000000000000000000a1","diligence":"0x3"},
			{"address":"0x00000000000000000000000000000000000000b2","diligence":"0x4"}]}`
	assert.JSONEq(t, epochJSON, s.answer(t, "wbft_getEpoch", `{}`))
	assert.JSONEq(t, `{"blockNumber":"0x2","blockHash":"`+common.Hash{3}.Hex()+`","timestamp":"0xb",
		"round":"0x5","prevRound":"0x7","gasTip":"0x9","randaoReveal":"0xee",
		"preparedSeal":{"sealers":"0x01","signature":"0x0101"},
		"committedSeal":{"sealers":"0x02","signature":"0x0202"},
		"prevPreparedSeal":{"sealers":"0x03","signature":"0x0303"},
		"prevCommittedSeal":{"sealers":"0x04","signature":"0x0404"},
		"epoch":`+epochJSON+`}`, s.answer(t, "wbft_getBlockExtra", `{"blockNumber":"0x2"}`))

	// first prepared 1 and 2 and committed only 1; it proposed 3.
	s.signed(t, 1, first, true, true)
	s.signed(t, 2, first, true, false)
	s.signed(t, 2, second, false, true)
	s.signed(t, 3, first, false, false)
	require.NoError(t, s.SetBlock(t.Context(), &model.Block{Number: 3, Hash: common.Hash{4}, Miner: first}))

	assert.JSONEq(t, `{"blockNumber":"0x2","blockHash":"`+common.Hash{3}.Hex()+`",
		"preparers":["0x00000000000000000000000000000000000000a1"],
		"committers":["0x00000000000000000000000000000000000000b2"]}`,
		s.answer(t, "wbft_getBlockSigners", `{"blockNumber":"0x2"}`))
	assert.JSONEq(t, `{"validatorAddress":"0x00000000000000000000000000000000000000a1",
		"fromBlock":"0x0","toBlock":"0x4","signingToBlock":"0x3",
		"prepareSignedCount":2,"prepareMissedCount":1,"commitSignedCount":1,"commitMissedCount":2,
		"blocksProposed":1,"lastProposedBlock":"0x3","lastCommittedBlock":"0x1"}`,
		s.answer(t, "wbft_getValidatorSigningStats", statsParams(first, 0, 4)))
}

func statsParams(validator common.Address, from, to uint64) string {
	return `{"validatorAddress":"` + validator.Hex() + `","fromBlock":"` + jsonrpc.Quantity(from) +
		`","toBlock":"` + jsonrpc.Quantity(to) + `"}`
}

// TestV2SigningThatCoversNoBlock: block 0 is signed by nobody.
func TestV2SigningThatCoversNoBlock(t *testing.T) {
	for latest, ranges := range map[uint64][][2]uint64{0: {{0, 0}}, 1: {{0, 0}, {0, 1}, {1, 1}}, 3: {{0, 0}, {3, 3}}} {
		s := newV2Store(t, 0, latest)
		for _, r := range ranges {
			assert.Contains(t, s.answer(t, "wbft_getValidatorSigningStats", statsParams(first, r[0], r[1])),
				`"signingToBlock":null`, "latest %d, range %v", latest, r)
		}
	}
}

// TestV2SigningStatsWhileBlocksArrive: the counts are those of the blocks up
// to signingToBlock, whatever is committed meanwhile.
func TestV2SigningStatsWhileBlocksArrive(t *testing.T) {
	s := newV2Store(t, 0, 3)
	s.signed(t, 1, first, true, true)
	s.signed(t, 2, first, true, true)
	arrived := false
	*s.before = func(op string, key []byte) {
		if op == "scan" && !arrived && bytes.HasPrefix(key, consensus.WBFTValidatorActivityKey(first, 0)) {
			arrived = true
			s.replace(t, 4, 5, second)
			require.NoError(t, s.SetLatestHeight(t.Context(), 4))
			s.signed(t, 3, first, true, true)
		}
	}
	result := s.answer(t, "wbft_getValidatorSigningStats", statsParams(first, 0, 3))
	assert.Contains(t, result, `"signingToBlock":"0x2"`)
	assert.Contains(t, result, `"prepareSignedCount":2,`)
}

// TestV2ReadWhileTheChainIsReplaced: an answer is of one chain.
func TestV2ReadWhileTheChainIsReplaced(t *testing.T) {
	t.Run("signing stats", func(t *testing.T) {
		s := newV2Store(t, 0, 3)
		s.signed(t, 1, first, true, true)
		s.signed(t, 2, first, true, true)
		s.once(scans(consensus.WBFTValidatorActivityKey(first, 0)), func() {
			s.signed(t, 2, first, false, false)
			s.replace(t, 3, 9, first)
		})
		result := s.answer(t, "wbft_getValidatorSigningStats", statsParams(first, 0, 3))
		assert.Contains(t, result, `"prepareSignedCount":1,`)
		assert.Contains(t, result, `"prepareMissedCount":1,`)
		assert.Contains(t, result, `"lastProposedBlock":"0x3"`)
	})
	t.Run("signers", func(t *testing.T) {
		s := newV2Store(t, 0, 3)
		s.signed(t, 1, first, true, true)
		s.once(scans(consensus.WBFTSignerPrepareIndexKeyPrefix(1)), func() {
			require.NoError(t, s.Delete(t.Context(), consensus.WBFTSignerPrepareIndexKey(1, first)))
			require.NoError(t, s.Delete(t.Context(), consensus.WBFTSignerCommitIndexKey(1, first)))
			s.signed(t, 1, second, true, true)
			s.replace(t, 2, 9, second)
		})
		result := s.answer(t, "wbft_getBlockSigners", `{"blockNumber":"0x1"}`)
		assert.Contains(t, result, `"preparers":["0x00000000000000000000000000000000000000b2"]`)
		assert.Contains(t, result, `"committers":["0x00000000000000000000000000000000000000b2"]`)
	})
	extra := func(op string, key []byte) bool {
		return op == "get" && bytes.Equal(key, consensus.WBFTBlockExtraKey(2))
	}
	t.Run("extra by number", func(t *testing.T) {
		s := newV2Store(t, 0, 3)
		s.once(extra, func() { s.replace(t, 2, 9, second) })
		assert.Contains(t, s.answer(t, "wbft_getBlockExtra", `{"blockNumber":"0x2"}`), `"round":"0x9"`)
	})
	t.Run("extra by hash", func(t *testing.T) {
		s := newV2Store(t, 0, 3)
		s.once(extra, func() { s.replace(t, 2, 9, second) })
		assert.Equal(t, "null", s.answer(t, "wbft_getBlockExtra", `{"blockHash":"`+common.Hash{3}.Hex()+`"}`))
	})
	t.Run("never the same", func(t *testing.T) {
		s := newV2Store(t, 0, 3)
		hash := byte(10)
		*s.after = func(op string, _ []byte) {
			if op == "scan" {
				hash++
				s.replace(t, 2, hash, second)
			}
		}
		_, code, body := s.call(t, "wbft_getBlockSigners", `{"blockNumber":"0x1"}`)
		assert.Equal(t, "-32603", code, body)
	})
}

// TestV2GenesisWithoutAReadableEpoch: the index started at genesis, so the
// numbers are unknown for another reason than a late start.
func TestV2GenesisWithoutAReadableEpoch(t *testing.T) {
	s := newV2Store(t, 0, 11)
	require.NoError(t, s.wbft.SaveEpochInfo(t.Context(), &consensus.EpochInfo{EpochNumber: 1, BlockNumber: 10}))
	core, logs := observer.New(zap.ErrorLevel)
	s.logger = zap.New(core)

	_, code, body := s.call(t, "wbft_getEpoch", `{"epochNumber":"0x1"}`)

	assert.Equal(t, "-32603", code, body)
	require.Len(t, logs.All(), 1)
	assert.Contains(t, logs.All()[0].ContextMap()["error"], "genesis")
}
