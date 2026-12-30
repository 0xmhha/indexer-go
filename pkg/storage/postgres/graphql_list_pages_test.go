package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// pagedStore is what the list paging tests write to and read from.
type pagedStore interface {
	port.QueryStore
	port.ModuleIndexWriter
	SetBlock(ctx context.Context, block *model.Block) error
	SetReceipt(ctx context.Context, receipt *model.Receipt) error
	IndexLogs(ctx context.Context, logs []*model.Log) error
	SetLatestHeight(ctx context.Context, height uint64) error
	AddTransactionToAddressIndex(ctx context.Context, addr common.Address, txHash common.Hash) error
	SetFeatureState(ctx context.Context, name string, st port.FeatureState) error
}

// onBothDrivers runs test on a Pebble store and on a PostgreSQL store (the
// second is skipped without INDEXER_TEST_POSTGRES).
func onBothDrivers(t *testing.T, test func(t *testing.T, store pagedStore)) {
	t.Run("pebble", func(t *testing.T) {
		st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })
		test(t, st)
	})
	t.Run("postgres", func(t *testing.T) {
		if testing.Short() {
			t.Skip("long: pages of a range of 10,000 blocks, one statement per block")
		}
		test(t, newTestStore(t))
	})
}

// connPage is one page of a connection.
type connPage struct {
	Nodes          []map[string]interface{} `json:"nodes"`
	TotalCount     int                      `json:"totalCount"`
	ScannedThrough *string                  `json:"scannedThrough"`
	PageInfo       struct {
		HasNextPage     bool    `json:"hasNextPage"`
		HasPreviousPage bool    `json:"hasPreviousPage"`
		EndCursor       *string `json:"endCursor"`
	} `json:"pageInfo"`
}

func readConnPage(h *graphql.Handler, field, query string, variables map[string]interface{}) (*connPage, error) {
	res := h.ExecuteQuery(query, variables)
	if len(res.Errors) > 0 {
		return nil, res.Errors[0]
	}
	raw, err := json.Marshal(res.Data)
	if err != nil {
		return nil, err
	}
	var out map[string]*connPage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out[field], nil
}

var (
	logAddrA = common.HexToAddress("0x000000000000000000000000000000000000a001")
	logAddrB = common.HexToAddress("0x000000000000000000000000000000000000b001")
	logTop   = common.HexToHash("0x01")
	logOther = common.HexToHash("0x02")
	logRare  = common.HexToHash("0x03")
)

type logSpec struct {
	address common.Address
	topic   common.Hash
}

func logTxHash(block uint64, tx int) common.Hash {
	return crypto.Keccak256Hash([]byte(fmt.Sprintf("tx-%d-%d", block, tx)))
}

// seedLogBlock stores a block whose transactions emit the given logs.
func seedLogBlock(t *testing.T, store pagedStore, height uint64, txs ...[]logSpec) {
	t.Helper()
	ctx := context.Background()
	b := &model.Block{Number: height, Time: 1000 + height, Hash: crypto.Keccak256Hash([]byte(fmt.Sprintf("block-%d", height)))}
	for i := range txs {
		to := common.Address{2}
		b.Transactions = append(b.Transactions, &model.Transaction{
			Hash: logTxHash(height, i), From: common.Address{1}, To: &to,
			Value: new(big.Int), BlockHash: b.Hash, BlockNumber: height, Index: uint(i),
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
		})
	}
	require.NoError(t, store.SetBlock(ctx, b))
	index := uint(0)
	for i, specs := range txs {
		logs := make([]*model.Log, 0, len(specs))
		for _, spec := range specs {
			logs = append(logs, &model.Log{
				Address: spec.address, Topics: []common.Hash{spec.topic}, Data: []byte{byte(index)},
				BlockNumber: height, BlockHash: b.Hash, TxHash: logTxHash(height, i), TxIndex: uint(i), Index: index,
			})
			index++
		}
		require.NoError(t, store.SetReceipt(ctx, &model.Receipt{
			TxHash: logTxHash(height, i), TxIndex: uint(i), BlockHash: b.Hash, BlockNumber: height,
			Status: 1, GasUsed: 21000, CumulativeGasUsed: 21000, Logs: logs,
		}))
		require.NoError(t, store.IndexLogs(ctx, logs))
	}
}

// seedLogs stores a block with many logs, matches far apart (past the scan
// window of a query without a filter and across log index windows) and a
// few others.
func seedLogs(t *testing.T, store pagedStore) {
	t.Helper()
	a, b, rare := logSpec{logAddrA, logTop}, logSpec{logAddrB, logOther}, logSpec{logAddrA, logRare}
	seedLogBlock(t, store, 1, []logSpec{a, b})
	var busy [][]logSpec
	for range 3 {
		busy = append(busy, []logSpec{a, b, a, a, b, a, b, a, a})
	}
	seedLogBlock(t, store, 3, busy...)
	seedLogBlock(t, store, 5, []logSpec{rare})
	seedLogBlock(t, store, 9999, []logSpec{rare, b})
	seedLogBlock(t, store, 10004, []logSpec{rare})
	seedLogBlock(t, store, 20003, []logSpec{a, rare})
	require.NoError(t, store.SetLatestHeight(context.Background(), 20005))
}

const logsQuery = `query($filter: LogFilter!, $pagination: PaginationInput) {
	logs(filter: $filter, pagination: $pagination) {
		nodes { blockNumber logIndex transactionHash address }
		totalCount scannedThrough pageInfo { hasNextPage hasPreviousPage endCursor }
	}
}`

func logsPage(h *graphql.Handler, filter, pagination map[string]interface{}) (*connPage, error) {
	return readConnPage(h, "logs", logsQuery, map[string]interface{}{"filter": filter, "pagination": pagination})
}

func logKeys(nodes []map[string]interface{}) []string {
	keys := []string{}
	for _, n := range nodes {
		keys = append(keys, fmt.Sprintf("%v/%v", n["blockNumber"], n["logIndex"]))
	}
	return keys
}

// TestGraphQLLogsPageByCursor follows pageInfo.endCursor through every way
// logs reads: the pages join into the one long list.
func TestGraphQLLogsPageByCursor(t *testing.T) {
	onBothDrivers(t, func(t *testing.T, store pagedStore) {
		seedLogs(t, store)
		h, err := graphql.NewHandler(store, zap.NewNop())
		require.NoError(t, err)

		type m = map[string]interface{}
		for _, c := range []struct {
			name    string
			filter  m
			want    int   // matches in the range read
			limits  []int // page sizes; want itself ends a page exactly
			scanned string
		}{
			{"block range", m{"blockNumberFrom": "1", "blockNumberTo": "10"}, 30, []int{1, 7, 10, 30}, ""},
			{"block range, rare match", m{"blockNumberFrom": "1", "blockNumberTo": "10", "topics": []string{logRare.Hex()}}, 1, []int{1}, ""},
			{"range cut at the limit", m{"blockNumberFrom": "1"}, 32, []int{16}, "10001"},
			{"address index", m{"address": logAddrA.Hex()}, 24, []int{1, 5, 24}, ""},
			{"address and topic", m{"address": logAddrA.Hex(), "topics": []string{logRare.Hex()}}, 4, []int{1, 2, 4}, ""},
			{"topic index, rare match", m{"topics": []string{logRare.Hex()}}, 4, []int{1, 3}, ""},
			{"topic index, busy block", m{"topics": []string{logOther.Hex()}}, 11, []int{4, 11}, ""},
			{"no filter, bounded scan", m{}, 32, []int{32, 16}, "9999"},
		} {
			t.Run(c.name, func(t *testing.T) {
				long, err := logsPage(h, c.filter, m{"limit": 100})
				require.NoError(t, err)
				want := logKeys(long.Nodes)
				require.Len(t, want, c.want)

				for _, limit := range c.limits {
					var got []string
					pagination := m{"limit": limit}
					for {
						page, err := logsPage(h, c.filter, pagination)
						require.NoError(t, err)
						keys := logKeys(page.Nodes)
						require.NotEmpty(t, keys, "limit %d: an empty page after %d logs", limit, len(got))
						got = append(got, keys...)
						require.LessOrEqual(t, len(got), len(want), "limit %d: a log comes twice", limit)
						require.Equal(t, len(got) < len(want), page.PageInfo.HasNextPage, "limit %d after %d logs", limit, len(got))
						if !page.PageInfo.HasNextPage {
							break
						}
						require.Len(t, keys, limit)
						require.NotNil(t, page.PageInfo.EndCursor)
						pagination = m{"limit": limit, "after": *page.PageInfo.EndCursor}
					}
					assert.Equal(t, want, got, "limit %d", limit)
				}

				// offset alone is as before; with a cursor it is ignored.
				if c.want > 3 {
					page, err := logsPage(h, c.filter, m{"limit": 2, "offset": 1})
					require.NoError(t, err)
					assert.Equal(t, want[1:3], logKeys(page.Nodes))
					next, err := logsPage(h, c.filter, m{"limit": 2, "offset": 7, "after": *page.PageInfo.EndCursor})
					require.NoError(t, err)
					assert.Equal(t, want[3:min(5, len(want))], logKeys(next.Nodes))
					assert.True(t, next.PageInfo.HasPreviousPage)
					if c.scanned == "10001" {
						require.NotNil(t, next.ScannedThrough)
						assert.Equal(t, c.scanned, *next.ScannedThrough)
						assert.Equal(t, c.want, next.TotalCount, "totalCount of a range counts the range")
					}
				}
				if c.scanned != "" {
					last, err := logsPage(h, c.filter, m{"limit": 100})
					require.NoError(t, err)
					require.NotNil(t, last.ScannedThrough)
					assert.Equal(t, c.scanned, *last.ScannedThrough)
				}
			})
		}

		t.Run("cursor of another list", func(t *testing.T) {
			first := func(filter m) string {
				page, err := logsPage(h, filter, m{"limit": 1})
				require.NoError(t, err)
				return *page.PageInfo.EndCursor
			}
			ofAddressA := first(m{"address": logAddrA.Hex()})
			ofBlock5 := first(m{"blockNumberFrom": "5", "blockNumberTo": "5"})
			unknown := logTxHash(77, 0).Hex() + ":0"
			for name, c := range map[string]struct {
				filter m
				after  string
			}{
				"not a cursor":            {m{}, "x"},
				"transaction hash only":   {m{}, logTxHash(1, 0).Hex()},
				"no log index":            {m{}, logTxHash(1, 0).Hex() + ":"},
				"negative log index":      {m{}, logTxHash(1, 0).Hex() + ":-1"},
				"short hash":              {m{}, "0x01:0"},
				"unknown transaction":     {m{}, unknown},
				"unknown, in a range":     {m{"blockNumberFrom": "1", "blockNumberTo": "10"}, unknown},
				"unknown, by address":     {m{"address": logAddrA.Hex()}, unknown},
				"log index of another tx": {m{}, logTxHash(1, 0).Hex() + ":1000"},
				"filtered out":            {m{"address": logAddrB.Hex()}, ofAddressA},
				"filtered out in a range": {m{"address": logAddrB.Hex(), "blockNumberFrom": "1", "blockNumberTo": "10"}, ofAddressA},
				"before the range":        {m{"blockNumberFrom": "9", "blockNumberTo": "10"}, ofBlock5},
				"past the scan window":    {m{}, logTxHash(20003, 0).Hex() + ":0"},
			} {
				_, err := logsPage(h, c.filter, m{"limit": 2, "after": c.after})
				require.Error(t, err, name)
				assert.Contains(t, err.Error(), "invalid pagination cursor", name)
			}
		})

		t.Run("new blocks", func(t *testing.T) {
			filter := m{"address": logAddrB.Hex()}
			before, err := logsPage(h, filter, m{"limit": 100})
			require.NoError(t, err)
			first, err := logsPage(h, filter, m{"limit": 2})
			require.NoError(t, err)
			seedLogBlock(t, store, 20006, []logSpec{{logAddrB, logOther}})
			require.NoError(t, store.SetLatestHeight(context.Background(), 20006))
			rest, err := logsPage(h, filter, m{"limit": 100, "after": *first.PageInfo.EndCursor})
			require.NoError(t, err)
			assert.Equal(t, append(logKeys(before.Nodes), "20006/0"), append(logKeys(first.Nodes), logKeys(rest.Nodes)...))
		})
	})
}

// TestGraphQLInstalledModulesByAccountAndType: with both filters the list
// holds the account's modules of that type, in full pages.
func TestGraphQLInstalledModulesByAccountAndType(t *testing.T) {
	onBothDrivers(t, func(t *testing.T, store pagedStore) {
		ctx := context.Background()
		account, other := common.HexToAddress("0x5a01"), common.HexToAddress("0x5a02")
		save := func(account common.Address, n uint64, typ port.ModuleType) {
			require.NoError(t, store.SaveInstalledModule(ctx, &port.InstalledModule{
				Account: account, Module: common.BigToAddress(new(big.Int).SetUint64(0x5b00 + n)),
				ModuleType: typ, InstalledAt: n, Active: true,
			}))
		}
		// Validators come in a run and then alone, far apart; executors
		// fill the gaps.
		var validators []string
		for n := uint64(250); n >= 1; n-- {
			if n%90 == 1 || n > 245 || n == 151 { // 151: the last of the first read
				validators = append(validators, fmt.Sprint(n))
				save(account, n, port.ModuleTypeValidator)
			} else {
				save(account, n, port.ModuleTypeExecutor)
			}
		}
		save(other, 300, port.ModuleTypeValidator)
		require.Len(t, validators, 9)
		h, err := graphql.NewHandler(store, zap.NewNop())
		require.NoError(t, err)

		type m = map[string]interface{}
		page := func(typ string, pagination m) *connPage {
			out, err := readConnPage(h, "installedModules", `query($account: String, $type: String, $pagination: PaginationInput) {
				installedModules(account: $account, moduleType: $type, pagination: $pagination) {
					nodes { installedAt moduleType account } totalCount pageInfo { hasNextPage hasPreviousPage endCursor }
				}
			}`, m{"account": account.Hex(), "type": typ, "pagination": pagination})
			require.NoError(t, err)
			return out
		}
		blocks := func(p *connPage) []string {
			out := []string{}
			for _, n := range p.Nodes {
				out = append(out, n["installedAt"].(string))
			}
			return out
		}
		for _, limit := range []int{1, 3, 7, 9, 100} {
			var got []string
			pagination := m{"limit": limit}
			for {
				p := page("VALIDATOR", pagination)
				got = append(got, blocks(p)...)
				require.LessOrEqual(t, len(got), len(validators), "limit %d", limit)
				require.Equal(t, len(p.Nodes), p.TotalCount)
				require.Equal(t, len(got) < len(validators), p.PageInfo.HasNextPage, "limit %d after %d", limit, len(got))
				if !p.PageInfo.HasNextPage {
					break
				}
				require.Len(t, p.Nodes, limit, "a page with more to come is full")
				pagination = m{"limit": limit, "after": *p.PageInfo.EndCursor}
			}
			assert.Equal(t, validators, got, "limit %d", limit)
		}

		offset := page("VALIDATOR", m{"limit": 3, "offset": 4})
		assert.Equal(t, validators[4:7], blocks(offset), "offset counts matching modules")
		assert.True(t, offset.PageInfo.HasPreviousPage)
		next := page("VALIDATOR", m{"limit": 3, "offset": 4, "after": *offset.PageInfo.EndCursor})
		assert.Equal(t, validators[7:], blocks(next))
		assert.Empty(t, blocks(page("VALIDATOR", m{"limit": 3, "offset": 9})))
		assert.Empty(t, blocks(page("HOOK", m{"limit": 3})))
		assert.False(t, page("HOOK", m{"limit": 3}).PageInfo.HasNextPage)

		_, err = readConnPage(h, "installedModules", fmt.Sprintf(
			`{ installedModules(account: "%s", moduleType: "VALIDATOR", pagination: {after: "x"}) { totalCount } }`, account.Hex()), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid pagination cursor")
	})
}

// TestGraphQLTransactionsPageByCursor follows pageInfo.endCursor through every
// way transactions reads: the pages join into the list.
func TestGraphQLTransactionsPageByCursor(t *testing.T) {
	onBothDrivers(t, func(t *testing.T, store pagedStore) {
		ctx := context.Background()
		// seedLogs holds transactions far apart; a block with more of them
		// than one read of the address index follows.
		seedLogs(t, store)
		seedLogBlock(t, store, 20004, make([][]logSpec, 300)...)
		counts := []struct {
			height uint64
			txs    int
		}{{20004, 300}, {20003, 1}, {10004, 1}, {9999, 1}, {5, 1}, {3, 3}, {1, 1}}
		list := func(from, to uint64) []string {
			hashes := []string{}
			for _, c := range counts {
				for i := c.txs - 1; i >= 0 && c.height >= from && c.height <= to; i-- {
					hashes = append(hashes, logTxHash(c.height, i).Hex())
				}
			}
			return hashes
		}
		for i := len(counts) - 1; i >= 0; i-- {
			for j := range counts[i].txs {
				require.NoError(t, store.AddTransactionToAddressIndex(ctx, common.Address{1}, logTxHash(counts[i].height, j)))
			}
		}
		h, err := graphql.NewHandler(store, zap.NewNop())
		require.NoError(t, err)

		type m = map[string]interface{}
		page := func(filter, pagination m) (*connPage, error) {
			return readConnPage(h, "transactions", `query($filter: TransactionFilter, $pagination: PaginationInput) {
				transactions(filter: $filter, pagination: $pagination) {
					nodes { hash } totalCount scannedThrough pageInfo { hasNextPage hasPreviousPage endCursor }
				}
			}`, m{"filter": filter, "pagination": pagination})
		}
		walk := func(t *testing.T, filter m, limit int) []string {
			got := []string{}
			pagination := m{"limit": limit}
			for {
				p, err := page(filter, pagination)
				require.NoError(t, err)
				for _, n := range p.Nodes {
					got = append(got, n["hash"].(string))
				}
				require.LessOrEqual(t, len(got), 400, "the walk does not end")
				if !p.PageInfo.HasNextPage {
					return got
				}
				require.Len(t, p.Nodes, limit)
				pagination = m{"limit": limit, "after": *p.PageInfo.EndCursor}
			}
		}
		check := func(t *testing.T, filter m, want []string) {
			limits := []int{7, 100}
			if len(want) < 20 {
				limits = []int{1, 2, len(want)}
			}
			for _, limit := range limits {
				assert.Equal(t, want, walk(t, filter, limit), "limit %d", limit)
			}
		}
		from := common.Address{1}.Hex()
		for name, c := range map[string]struct {
			filter m
			want   []string
		}{
			// Without a range the newest 10,000 blocks are read, from 10006.
			"scan":                   {m{}, list(10006, 20005)},
			"scan by type":           {m{"type": 0}, list(10006, 20005)},
			"range":                  {m{"blockNumberFrom": "3", "blockNumberTo": "9999"}, list(3, 9999)},
			"range cut at the limit": {m{"blockNumberTo": "20005"}, list(10005, 20005)},
			"range without an end":   {m{"blockNumberFrom": "1"}, list(10005, 20005)},
			"range with addresses":   {m{"blockNumberFrom": "1", "blockNumberTo": "10004", "from": from, "type": 0}, list(4, 10004)},
		} {
			t.Run(name, func(t *testing.T) { check(t, c.filter, c.want) })
		}
		t.Run("cut range behind a cursor", func(t *testing.T) {
			filter := m{"blockNumberTo": "20005"}
			first, err := page(filter, m{"limit": 2})
			require.NoError(t, err)
			next, err := page(filter, m{"limit": 2, "after": *first.PageInfo.EndCursor})
			require.NoError(t, err)
			require.NotNil(t, next.ScannedThrough)
			assert.Equal(t, "10005", *next.ScannedThrough)
		})
		t.Run("cursor below the blocks read", func(t *testing.T) {
			for _, filter := range []m{{}, {"blockNumberFrom": "1"}} {
				_, err := page(filter, m{"after": logTxHash(9999, 0).Hex()})
				require.ErrorContains(t, err, "invalid pagination cursor")
			}
		})

		require.NoError(t, store.SetFeatureState(ctx, "address.index", port.FeatureState{Active: true}))
		t.Run("address index", func(t *testing.T) { check(t, m{"from": from}, list(0, 20005)) })
	})
}

// TestGraphQLBlocksPageByCursor follows pageInfo.endCursor through the block
// lists. The PostgreSQL store reads a page of the newest-first list with its
// latest block window, which a cursor page must not use.
func TestGraphQLBlocksPageByCursor(t *testing.T) {
	onBothDrivers(t, func(t *testing.T, store pagedStore) {
		ctx := context.Background()
		for height := range uint64(30) {
			seedLogBlock(t, store, height+1)
		}
		require.NoError(t, store.SetLatestHeight(ctx, 30))
		h, err := graphql.NewHandler(store, zap.NewNop())
		require.NoError(t, err)

		type m = map[string]interface{}
		for name, c := range map[string]struct {
			filter      m
			newestFirst bool
			from, to    int
		}{
			"newest first": {m{}, true, 1, 30},
			"range":        {m{"numberFrom": "3", "numberTo": "27"}, false, 3, 27},
		} {
			t.Run(name, func(t *testing.T) {
				var want []string
				for i := c.from; i <= c.to; i++ {
					if c.newestFirst {
						want = append(want, fmt.Sprint(c.to+c.from-i))
					} else {
						want = append(want, fmt.Sprint(i))
					}
				}
				for _, limit := range []int{1, 7} {
					got := []string{}
					pagination := m{"limit": limit}
					for {
						p, err := readConnPage(h, "blocks", `query($filter: BlockFilter, $pagination: PaginationInput) {
							blocks(filter: $filter, pagination: $pagination) {
								nodes { number } totalCount pageInfo { hasNextPage hasPreviousPage endCursor }
							}
						}`, m{"filter": c.filter, "pagination": pagination})
						require.NoError(t, err)
						keys := make([]string, len(p.Nodes))
						for i, n := range p.Nodes {
							keys[i] = n["number"].(string)
						}
						if c.newestFirst { // a page is ascending inside
							slices.Reverse(keys)
						}
						got = append(got, keys...)
						require.LessOrEqual(t, len(got), len(want), "limit %d: a block comes twice", limit)
						if !p.PageInfo.HasNextPage {
							break
						}
						require.NotNil(t, p.PageInfo.EndCursor)
						pagination = m{"limit": limit, "after": *p.PageInfo.EndCursor}
					}
					assert.Equal(t, want, got, "limit %d", limit)
				}
			})
		}
	})
}
