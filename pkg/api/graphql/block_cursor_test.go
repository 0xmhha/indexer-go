package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var (
	cursorFromA = common.HexToAddress("0x000000000000000000000000000000000000f00a")
	cursorFromB = common.HexToAddress("0x000000000000000000000000000000000000f00b")
	cursorToC   = common.HexToAddress("0x000000000000000000000000000000000000f00c")
	cursorToD   = common.HexToAddress("0x000000000000000000000000000000000000f00d")
	commonMiner = common.HexToAddress("0x000000000000000000000000000000000000e001")
	rareMiner   = common.HexToAddress("0x000000000000000000000000000000000000e002")
)

func cursorTxHash(fork byte, height uint64, i int) common.Hash {
	return common.BytesToHash([]byte(fmt.Sprintf("tx-%c-%d-%d", fork, height, i)))
}

// commitCursorBlocks stores the blocks [from, to] of one fork, each in its own
// block transaction so that a rollback can undo it. Block h holds h%3
// transactions; blocks 2 and 17 alone are mined by rareMiner.
func commitCursorBlocks(t *testing.T, s *storage.PebbleStorage, fork byte, from, to uint64) {
	t.Helper()
	for h := from; h <= to; h++ {
		b := &model.Block{Number: h, Time: 1000 + h, Miner: commonMiner, Hash: common.BytesToHash([]byte(fmt.Sprintf("block-%c-%d", fork, h)))}
		if h == 2 || h == 17 {
			b.Miner = rareMiner
		}
		for i := 0; i < int(h%3); i++ {
			sender, recipient := cursorFromA, cursorToC
			if (h+uint64(i))%2 == 0 {
				sender = cursorFromB
			}
			if h%5 == 0 {
				recipient = cursorToD
			}
			b.Transactions = append(b.Transactions, &model.Transaction{
				Hash: cursorTxHash(fork, h, i), Type: uint8(2 * (h % 2)), From: sender, To: &recipient,
				Value: new(big.Int), BlockHash: b.Hash, BlockNumber: h, Index: uint(i),
				Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
			})
		}
		ctx, tx, err := s.BeginBlock(context.Background())
		require.NoError(t, err)
		tx.SetHeight(h)
		require.NoError(t, s.SetBlock(ctx, b))
		for _, x := range b.Transactions {
			require.NoError(t, s.AddTransactionToAddressIndex(ctx, x.From, x.Hash))
			require.NoError(t, s.AddTransactionToAddressIndex(ctx, *x.To, x.Hash))
			require.NoError(t, s.SetReceipt(ctx, &model.Receipt{
				TxHash: x.Hash, TxIndex: x.Index, BlockHash: b.Hash, BlockNumber: h, Status: 1,
				GasUsed: 21000, CumulativeGasUsed: 21000, Bloom: make([]byte, 256),
			}))
		}
		require.NoError(t, s.SetLatestHeight(ctx, h))
		require.NoError(t, tx.Commit())
	}
}

func cursorChain(t *testing.T, top uint64) *storage.PebbleStorage {
	t.Helper()
	s, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	commitCursorBlocks(t, s, 'a', 0, top)
	return s
}

type cursorPage struct {
	keys       []string // block numbers or transaction hashes, as answered
	total      int
	next, prev bool
	start, end *string
}

func readCursorPage(t *testing.T, h *Handler, field string, filter, pagination map[string]interface{}) (cursorPage, error) {
	t.Helper()
	input, key := "BlockFilter", "number"
	if field == "transactions" {
		input, key = "TransactionFilter", "hash"
	}
	res := h.ExecuteQuery(fmt.Sprintf(`query($filter: %s, $pagination: PaginationInput) {
		list: %s(filter: $filter, pagination: $pagination) {
			nodes { %s } totalCount pageInfo { hasNextPage hasPreviousPage startCursor endCursor }
		}
	}`, input, field, key), map[string]interface{}{"filter": filter, "pagination": pagination})
	if len(res.Errors) > 0 {
		return cursorPage{}, res.Errors[0]
	}
	raw, err := json.Marshal(res.Data)
	require.NoError(t, err)
	var out struct {
		List struct {
			Nodes      []map[string]string
			TotalCount int
			PageInfo   struct {
				HasNextPage, HasPreviousPage bool
				StartCursor, EndCursor       *string
			}
		}
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	p := cursorPage{keys: []string{}, total: out.List.TotalCount, next: out.List.PageInfo.HasNextPage,
		prev: out.List.PageInfo.HasPreviousPage, start: out.List.PageInfo.StartCursor, end: out.List.PageInfo.EndCursor}
	for _, n := range out.List.Nodes {
		p.keys = append(p.keys, n[key])
	}
	return p, nil
}

// newestBlocksFirst reports whether the pages of the list run from the newest
// block down; a page is ascending inside.
func newestBlocksFirst(field string, filter map[string]interface{}) bool {
	return field == "blocks" && filter["numberFrom"] == nil && filter["numberTo"] == nil
}

// walkPages follows endCursor from page and returns all the items in list
// order (for the newest-first block list: descending).
func walkPages(t *testing.T, h *Handler, field string, filter map[string]interface{}, limit int, page cursorPage) []string {
	t.Helper()
	got := []string{}
	for pages := 1; ; pages++ {
		keys := slices.Clone(page.keys)
		if newestBlocksFirst(field, filter) {
			slices.Reverse(keys)
		}
		got = append(got, keys...)
		require.LessOrEqual(t, len(page.keys), limit)
		if !page.next {
			return got
		}
		require.Less(t, pages, 100, "the walk does not end: %v", got)
		require.NotNil(t, page.end, "more follows but no cursor, after %v", got)
		var err error
		page, err = readCursorPage(t, h, field, filter, map[string]interface{}{"limit": limit, "after": *page.end})
		require.NoError(t, err)
		require.True(t, page.prev)
	}
}

// longList returns the whole list in list order, from one page.
func longList(t *testing.T, h *Handler, field string, filter map[string]interface{}) []string {
	t.Helper()
	page, err := readCursorPage(t, h, field, filter, map[string]interface{}{"limit": 100})
	require.NoError(t, err)
	if newestBlocksFirst(field, filter) {
		slices.Reverse(page.keys)
	}
	return page.keys
}

type cursorFilter = map[string]interface{}

func walkCases() []struct {
	field  string
	filter cursorFilter
} {
	return []struct {
		field  string
		filter cursorFilter
	}{
		{"blocks", cursorFilter{}},
		{"blocks", cursorFilter{"miner": rareMiner.Hex()}},
		{"blocks", cursorFilter{"timestampFrom": "1004", "timestampTo": "1011"}},
		{"blocks", cursorFilter{"numberFrom": "3", "numberTo": "27"}},
		{"blocks", cursorFilter{"numberFrom": "1"}},
		{"blocks", cursorFilter{"numberTo": "1000", "miner": rareMiner.Hex()}},
		{"blocks", cursorFilter{"numberFrom": "1", "numberTo": "30", "timestampFrom": "1020"}},
		{"transactions", cursorFilter{}},
		{"transactions", cursorFilter{"from": cursorFromA.Hex()}},
		{"transactions", cursorFilter{"to": cursorToD.Hex()}},
		{"transactions", cursorFilter{"type": 2}},
		{"transactions", cursorFilter{"from": cursorFromB.Hex(), "to": cursorToC.Hex(), "type": 0}},
		{"transactions", cursorFilter{"blockNumberFrom": "4", "blockNumberTo": "23"}},
		{"transactions", cursorFilter{"blockNumberFrom": "4", "blockNumberTo": "23", "from": cursorFromA.Hex()}},
		{"transactions", cursorFilter{"blockNumberFrom": "4"}},
		{"transactions", cursorFilter{"blockNumberTo": "23", "type": 2}},
	}
}

// TestGraphQLCursorWalks: following endCursor gives the items of the list, in
// its order, each once, with the block scans and with the address index.
func TestGraphQLCursorWalks(t *testing.T) {
	s := cursorChain(t, 30)
	h, err := NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	run := func(t *testing.T) {
		for _, c := range walkCases() {
			t.Run(fmt.Sprintf("%s %v", c.field, c.filter), func(t *testing.T) {
				want := longList(t, h, c.field, c.filter)
				require.NotEmpty(t, want)
				for _, limit := range []int{1, 2, 7, len(want)} {
					first, err := readCursorPage(t, h, c.field, c.filter, map[string]interface{}{"limit": limit})
					require.NoError(t, err)
					require.Equal(t, want, walkPages(t, h, c.field, c.filter, limit, first), "limit %d", limit)
				}
			})
		}
	}
	t.Run("block scan", run)
	require.NoError(t, s.SetFeatureState(context.Background(), addressIndexFeature, port.FeatureState{Active: true}))
	t.Run("address index", run)
}

// TestGraphQLCursorOnGrowingChain: blocks indexed between two pages neither
// repeat nor hide an item.
func TestGraphQLCursorOnGrowingChain(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		for _, c := range walkCases() {
			t.Run(fmt.Sprintf("%s %v indexed=%t", c.field, c.filter, indexed), func(t *testing.T) {
				s := cursorChain(t, 30)
				if indexed {
					require.NoError(t, s.SetFeatureState(context.Background(), addressIndexFeature, port.FeatureState{Active: true}))
				}
				h, err := NewHandler(s, zap.NewNop())
				require.NoError(t, err)
				before := longList(t, h, c.field, c.filter)
				first, err := readCursorPage(t, h, c.field, c.filter, map[string]interface{}{"limit": 2})
				require.NoError(t, err)
				commitCursorBlocks(t, s, 'a', 31, 37)
				want := before
				// A list that starts at the oldest block and has no upper end
				// goes on into the new blocks.
				if c.field == "blocks" && !newestBlocksFirst(c.field, c.filter) && c.filter["numberTo"] != "27" && c.filter["numberTo"] != "30" {
					want = longList(t, h, c.field, c.filter)
				}
				assert.Equal(t, want, walkPages(t, h, c.field, c.filter, 2, first))
			})
		}
	}
}

// TestGraphQLCursorAfterReorganization: a transaction cursor follows its
// transaction and is refused once it is gone; a block cursor names a height
// and is refused only while the chain is shorter than it.
func TestGraphQLCursorAfterReorganization(t *testing.T) {
	ctx := context.Background()
	for _, indexed := range []bool{false, true} {
		s := cursorChain(t, 30)
		if indexed {
			require.NoError(t, s.SetFeatureState(ctx, addressIndexFeature, port.FeatureState{Active: true}))
		}
		h, err := NewHandler(s, zap.NewNop())
		require.NoError(t, err)
		byFrom := cursorFilter{"from": cursorFromA.Hex()}
		first := func(field string, filter cursorFilter) string {
			p, err := readCursorPage(t, h, field, filter, map[string]interface{}{"limit": 1})
			require.NoError(t, err)
			require.NotNil(t, p.end)
			return *p.end
		}
		block, tx := first("blocks", cursorFilter{}), first("transactions", byFrom)
		require.Equal(t, "30", block)

		_, err = s.RollbackTo(ctx, 25, nil)
		require.NoError(t, err)
		refused := func(field string, filter cursorFilter, after string) {
			_, err := readCursorPage(t, h, field, filter, map[string]interface{}{"limit": 2, "after": after})
			require.ErrorContains(t, err, "invalid pagination cursor", "%s after %s, indexed %t", field, after, indexed)
		}
		refused("blocks", cursorFilter{}, block)
		refused("blocks", cursorFilter{"numberFrom": "1"}, block)
		refused("transactions", cursorFilter{}, tx)
		refused("transactions", byFrom, tx)
		refused("transactions", cursorFilter{"blockNumberFrom": "1"}, tx)

		commitCursorBlocks(t, s, 'b', 26, 32)
		refused("transactions", byFrom, tx)
		page, err := readCursorPage(t, h, "blocks", cursorFilter{}, map[string]interface{}{"limit": 3, "after": block})
		require.NoError(t, err)
		assert.Equal(t, []string{"27", "28", "29"}, page.keys)
	}
}

func TestGraphQLCursorRefusals(t *testing.T) {
	s := cursorChain(t, 30)
	h, err := NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	byA := cursorTxHash('a', 1, 0).Hex() // from cursorFromA, type 2, in block 1
	for _, c := range []struct {
		field  string
		filter cursorFilter
		after  string
	}{
		{"blocks", cursorFilter{}, "x"},
		{"blocks", cursorFilter{}, "-1"},
		{"blocks", cursorFilter{}, "0x5"},
		{"blocks", cursorFilter{}, "1.5"},
		{"blocks", cursorFilter{}, "99999999999999999999"},
		{"blocks", cursorFilter{}, byA},
		{"blocks", cursorFilter{}, "31"},
		{"blocks", cursorFilter{"numberFrom": "5", "numberTo": "20"}, "4"},
		{"blocks", cursorFilter{"numberFrom": "5", "numberTo": "20"}, "21"},
		{"blocks", cursorFilter{"numberTo": "1000"}, "31"},
		{"transactions", cursorFilter{}, "x"},
		{"transactions", cursorFilter{}, "5"},
		{"transactions", cursorFilter{}, "0x01"},
		{"transactions", cursorFilter{}, byA + "00"},
		{"transactions", cursorFilter{}, "0x00" + byA[2:]}, // its last 32 bytes are a hash
		{"transactions", cursorFilter{}, byA + ":0"},
		{"transactions", cursorFilter{}, cursorTxHash('z', 1, 0).Hex()},
		{"transactions", cursorFilter{"from": cursorFromB.Hex()}, byA},
		{"transactions", cursorFilter{"to": cursorToD.Hex()}, byA},
		{"transactions", cursorFilter{"type": 0}, byA},
		{"transactions", cursorFilter{"blockNumberFrom": "2", "blockNumberTo": "9"}, byA},
		{"transactions", cursorFilter{"blockNumberFrom": "2"}, byA},
		{"transactions", cursorFilter{"blockNumberTo": "9"}, cursorTxHash('a', 10, 0).Hex()},
	} {
		_, err := readCursorPage(t, h, c.field, c.filter, map[string]interface{}{"limit": 2, "after": c.after})
		require.Error(t, err, "%s %v after %q", c.field, c.filter, c.after)
		assert.Equal(t, "invalid pagination cursor", err.Error(), "%s %v after %q", c.field, c.filter, c.after)
	}
}

// TestGraphQLCursorPageInfo: offset is not used with a cursor, limit is
// bounded as without one, and the ends of a list and empty pages in the middle
// of a filtered one say how to go on.
func TestGraphQLCursorPageInfo(t *testing.T) {
	s := cursorChain(t, 120)
	h, err := NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	page := func(field string, filter cursorFilter, pagination map[string]interface{}) cursorPage {
		p, err := readCursorPage(t, h, field, filter, pagination)
		require.NoError(t, err)
		return p
	}
	text := func(s string) *string { return &s }
	type m = map[string]interface{}

	p := page("blocks", nil, m{"limit": 3})
	assert.Equal(t, cursorPage{keys: []string{"118", "119", "120"}, total: 121, next: true, start: text("120"), end: text("118")}, p)
	p = page("blocks", nil, m{"limit": 3, "offset": 50, "after": "118"})
	assert.Equal(t, cursorPage{keys: []string{"115", "116", "117"}, total: 121, next: true, prev: true, start: text("117"), end: text("115")}, p)
	for _, limit := range []int{0, 500} {
		p = page("blocks", nil, m{"limit": limit, "after": "118"})
		assert.Len(t, p.keys, map[int]int{0: 10, 500: 100}[limit])
	}
	assert.Equal(t, cursorPage{keys: []string{}, prev: true}, page("blocks", nil, m{"after": "0"}))
	assert.Equal(t, cursorPage{keys: []string{}, prev: true}, page("blocks", cursorFilter{"numberTo": "9"}, m{"after": "9"}))

	// An empty page in the middle: the cursor is the last block it read.
	rare := cursorFilter{"miner": rareMiner.Hex()}
	assert.Equal(t, cursorPage{keys: []string{}, next: true, end: text("116")}, page("blocks", rare, m{"limit": 5}))
	assert.Equal(t, cursorPage{keys: []string{}, next: true, prev: true, end: text("111")}, page("blocks", rare, m{"limit": 5, "after": "116"}))
	ranged := cursorFilter{"numberFrom": "3", "miner": rareMiner.Hex()}
	assert.Equal(t, cursorPage{keys: []string{}, next: true, end: text("7")}, page("blocks", ranged, m{"limit": 5}))
	assert.Equal(t, cursorPage{keys: []string{}, next: true, prev: true, end: text("12")}, page("blocks", ranged, m{"limit": 5, "after": "7"}))

	p = page("transactions", nil, m{"limit": 2})
	require.NotNil(t, p.end)
	p = page("transactions", nil, m{"limit": 2, "offset": 50, "after": *p.end})
	assert.Equal(t, []string{cursorTxHash('a', 118, 0).Hex(), cursorTxHash('a', 116, 1).Hex()}, p.keys)
	assert.True(t, p.prev)
	for _, limit := range []int{0, 500} {
		q := page("transactions", nil, m{"limit": limit, "after": *p.end})
		assert.Len(t, q.keys, map[int]int{0: 10, 500: 100}[limit])
	}
	end := page("transactions", nil, m{"after": cursorTxHash('a', 1, 0).Hex()})
	assert.Equal(t, cursorPage{keys: []string{}, total: p.total, prev: true}, end)
}

// readHeights counts the block heights asked of the store.
type readHeights struct {
	*storage.PebbleStorage
	n *int
}

func (s readHeights) GetBlock(ctx context.Context, h uint64) (*model.Block, error) {
	*s.n++
	return s.PebbleStorage.GetBlock(ctx, h)
}

func (s readHeights) GetBlocks(ctx context.Context, from, to uint64) ([]*model.Block, error) {
	*s.n += int(to - from + 1)
	return s.PebbleStorage.GetBlocks(ctx, from, to)
}

// TestGraphQLCursorPageCost: a page deep in a list reads about as many blocks
// as the first.
func TestGraphQLCursorPageCost(t *testing.T) {
	s := cursorChain(t, 600)
	n := 0
	h, err := NewHandler(readHeights{s, &n}, zap.NewNop())
	require.NoError(t, err)
	for _, c := range []struct {
		name   string
		filter cursorFilter
		field  string
		after  string
		most   int
	}{
		{"blocks, newest first", cursorFilter{}, "blocks", "100", 5},
		{"blocks, range", cursorFilter{"numberFrom": "1"}, "blocks", "500", 5},
		{"transactions", cursorFilter{}, "transactions", cursorTxHash('a', 100, 0).Hex(), 20},
		{"transactions, range", cursorFilter{"blockNumberFrom": "1", "blockNumberTo": "600"}, "transactions", cursorTxHash('a', 100, 0).Hex(), 20},
		{"transactions, range and filter", cursorFilter{"blockNumberFrom": "1", "type": 0}, "transactions", cursorTxHash('a', 100, 0).Hex(), 40},
	} {
		n = 0
		p, err := readCursorPage(t, h, c.field, c.filter, map[string]interface{}{"limit": 5, "after": c.after})
		require.NoError(t, err, c.name)
		require.Len(t, p.keys, 5, c.name)
		assert.LessOrEqual(t, n, c.most, c.name)
	}
}

// brokenLookup fails every transaction lookup.
type brokenLookup struct{ *storage.PebbleStorage }

func (brokenLookup) GetTransaction(context.Context, common.Hash) (*model.Transaction, *port.TxLocation, error) {
	return nil, nil, errors.New("disk")
}

// TestGraphQLCursorStoreFailure: a failure of the store is not an invalid
// cursor.
func TestGraphQLCursorStoreFailure(t *testing.T) {
	h, err := NewHandler(brokenLookup{cursorChain(t, 3)}, zap.NewNop())
	require.NoError(t, err)
	_, err = readCursorPage(t, h, "transactions", nil, map[string]interface{}{"after": "0x" + strings.Repeat("ab", 32)})
	require.ErrorContains(t, err, "cursor's transaction")
}

// TestGraphQLBlocksBeyondTheTip: a range that ends beyond the latest height
// has no next page once nothing indexed follows.
func TestGraphQLBlocksBeyondTheTip(t *testing.T) {
	h, err := NewHandler(cursorChain(t, 29), zap.NewNop())
	require.NoError(t, err)
	type m = map[string]interface{}
	text := func(s string) *string { return &s }
	page := func(filter, pagination m) cursorPage {
		p, err := readCursorPage(t, h, "blocks", filter, pagination)
		require.NoError(t, err)
		return p
	}
	ahead := cursorFilter{"numberFrom": "100", "numberTo": "200"}
	assert.Equal(t, cursorPage{keys: []string{}, total: 30}, page(ahead, m{"limit": 10}))
	upTo := cursorFilter{"numberTo": "200"}
	assert.Equal(t, cursorPage{keys: []string{}, total: 30, prev: true}, page(upTo, m{"limit": 10, "offset": 40}))

	p := page(upTo, m{"limit": 3, "offset": 25})
	assert.Equal(t, cursorPage{keys: []string{"25", "26", "27"}, total: 30, next: true, prev: true, start: text("25"), end: text("27")}, p)
	last := cursorPage{keys: []string{"28", "29"}, total: 30, prev: true, start: text("28"), end: text("29")}
	assert.Equal(t, last, page(upTo, m{"limit": 3, "after": "27"}))
	last.keys, last.start = []string{"27", "28", "29"}, text("27")
	assert.Equal(t, last, page(upTo, m{"limit": 3, "offset": 27}))
	assert.Equal(t, cursorPage{keys: []string{}, total: 30, prev: true}, page(upTo, m{"limit": 3, "after": "29"}))
}

// TestGraphQLCursorOnRepeatedIndexEntries: an address index that holds a
// block's entries twice (written before blocks were atomic) gives each
// transaction once.
func TestGraphQLCursorOnRepeatedIndexEntries(t *testing.T) {
	ctx := context.Background()
	s := cursorChain(t, 8)
	require.NoError(t, s.SetFeatureState(ctx, addressIndexFeature, port.FeatureState{Active: true}))
	again := func(height uint64) {
		b, err := s.GetBlock(ctx, height)
		require.NoError(t, err)
		for _, x := range b.Transactions {
			require.NoError(t, s.AddTransactionToAddressIndex(ctx, x.From, x.Hash))
		}
	}
	// Block 8 twice at the head, then block 10 on top of it.
	again(8)
	commitCursorBlocks(t, s, 'a', 9, 10)
	h, err := NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	filter := cursorFilter{"from": cursorFromA.Hex()}
	want := longList(t, h, "transactions", filter)
	require.NotEmpty(t, want)
	for _, limit := range []int{1, 2, 3} {
		first, err := readCursorPage(t, h, "transactions", filter, map[string]interface{}{"limit": limit})
		require.NoError(t, err)
		assert.Equal(t, want, walkPages(t, h, "transactions", filter, limit, first), "limit %d", limit)
	}
}

// movedLookup answers a place in the block that the block does not have, as a
// reorganization between the two reads of a request can.
type movedLookup struct{ *storage.PebbleStorage }

func (s movedLookup) GetTransaction(ctx context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, error) {
	tx, location, err := s.PebbleStorage.GetTransaction(ctx, hash)
	if err == nil {
		location.TxIndex = 99
	}
	return tx, location, err
}

func TestGraphQLCursorPastTheEndOfItsBlock(t *testing.T) {
	h, err := NewHandler(movedLookup{cursorChain(t, 8)}, zap.NewNop())
	require.NoError(t, err)
	p, err := readCursorPage(t, h, "transactions", nil, map[string]interface{}{"limit": 2, "after": cursorTxHash('a', 8, 0).Hex()})
	require.NoError(t, err)
	assert.Equal(t, []string{cursorTxHash('a', 8, 1).Hex(), cursorTxHash('a', 8, 0).Hex()}, p.keys)
}

// TestGraphQLCursorAboveTheLatestHeight: a transaction stored above the latest
// height is not in the list, so it is not a cursor of it.
func TestGraphQLCursorAboveTheLatestHeight(t *testing.T) {
	s := cursorChain(t, 30)
	require.NoError(t, s.SetLatestHeight(context.Background(), 20))
	h, err := NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	for _, filter := range []cursorFilter{{}, {"blockNumberFrom": "1", "blockNumberTo": "30"}} {
		_, err := readCursorPage(t, h, "transactions", filter, map[string]interface{}{"after": cursorTxHash('a', 25, 0).Hex()})
		require.ErrorContains(t, err, "invalid pagination cursor", "%v", filter)
	}
}

// damagedBlock cannot read one block, which the store's type heights show to
// hold no transaction of the type asked for.
type damagedBlock struct {
	*storage.PebbleStorage
	height uint64
}

func (s damagedBlock) GetBlock(ctx context.Context, h uint64) (*model.Block, error) {
	if h == s.height {
		return nil, errors.New("damaged")
	}
	return s.PebbleStorage.GetBlock(ctx, h)
}

func (s damagedBlock) GetBlocks(ctx context.Context, from, to uint64) ([]*model.Block, error) {
	if from <= s.height && s.height <= to {
		return nil, errors.New("damaged")
	}
	return s.PebbleStorage.GetBlocks(ctx, from, to)
}

// HeightsWithTransactionType implements port.TransactionHeightReader.
func (s damagedBlock) HeightsWithTransactionType(ctx context.Context, txType int, from, to uint64) ([]uint64, uint64, bool) {
	var heights []uint64
	for h := from; h <= to; h++ {
		b, err := s.PebbleStorage.GetBlock(ctx, h)
		if err != nil {
			return nil, 0, false
		}
		if slices.ContainsFunc(b.Transactions, func(x *model.Transaction) bool { return int(x.Type) == txType }) {
			heights = append(heights, h)
		}
	}
	return heights, to, true
}

// TestGraphQLCursorSkipsUnreadableBlocksWithoutTheType: a ranged cursor page
// with a type answers as the list does when such a block cannot be read.
func TestGraphQLCursorSkipsUnreadableBlocksWithoutTheType(t *testing.T) {
	// Type 2 is in the odd heights, so 8 holds none.
	h, err := NewHandler(damagedBlock{cursorChain(t, 12), 8}, zap.NewNop())
	require.NoError(t, err)
	filter := cursorFilter{"blockNumberFrom": "1", "blockNumberTo": "12", "type": 2}
	want := longList(t, h, "transactions", filter)
	require.NotEmpty(t, want)
	first, err := readCursorPage(t, h, "transactions", filter, map[string]interface{}{"limit": 1})
	require.NoError(t, err)
	assert.Equal(t, want, walkPages(t, h, "transactions", filter, 1, first))
}
