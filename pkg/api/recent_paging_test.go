package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
)

// recentStore is what the recent-list paging test writes and serves.
type recentStore interface {
	port.QueryStore
	port.UserOpIndexWriter
	port.ModuleIndexWriter
}

func recentStores(t *testing.T) map[string]func(*testing.T) recentStore {
	t.Helper()
	stores := map[string]func(*testing.T) recentStore{
		"pebble": func(t *testing.T) recentStore {
			st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, st.Close()) })
			return st
		},
	}
	if dsn := os.Getenv("INDEXER_TEST_POSTGRES"); dsn != "" {
		stores["postgres"] = func(t *testing.T) recentStore {
			ctx := context.Background()
			schema := fmt.Sprintf("api_recent_%d", time.Now().UnixNano())
			st, err := postgres.Open(ctx, postgres.Options{DSN: dsn, Schema: schema, MaxConns: 4})
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, st.Close())
				conn, err := pgx.Connect(ctx, dsn)
				require.NoError(t, err)
				defer func() { _ = conn.Close(ctx) }()
				_, err = conn.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
				require.NoError(t, err)
			})
			return st
		}
	}
	return stores
}

// TestRecentListPagesByOffset: userOperations without a sender and
// installedModules without a filter are paged by offset over the recent
// list, past the size of one page, up to api.max_offset.
func TestRecentListPagesByOffset(t *testing.T) {
	const (
		total     = 250
		pageSize  = 40
		maxOffset = 300
	)
	for name, open := range recentStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			st := open(t)
			var wantOps, wantModules []string
			for i := 1; i <= total; i++ {
				n := big.NewInt(int64(i))
				require.NoError(t, st.SaveUserOp(ctx, &userop.UserOperation{
					Hash: common.BigToHash(n), Sender: common.Address{0xa1},
					// Twelve operations per block, three per transaction: pages end
					// inside a block and inside a transaction.
					BlockNumber: uint64((i-1)/12 + 1), TransactionHash: common.BigToHash(big.NewInt(int64((i-1)/3 + 1))),
					BundleIndex: uint32((i - 1) % 3),
				}))
				require.NoError(t, st.SaveInstalledModule(ctx, &port.InstalledModule{
					Account: common.Address{0xa1}, Module: common.BigToAddress(n),
					ModuleType: port.ModuleTypeValidator, InstalledAt: uint64(i), Active: true,
				}))
			}
			for i := total; i >= 1; i-- {
				wantOps = append(wantOps, common.BigToHash(big.NewInt(int64(i))).Hex())
				wantModules = append(wantModules, common.BigToAddress(big.NewInt(int64(i))).Hex())
			}

			cfg := DefaultConfig()
			cfg.EnableRateLimit = false
			cfg.MaxOffset = maxOffset
			server, err := NewServer(cfg, zap.NewNop(), st)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, server.Stop(ctx)) })
			web := httptest.NewServer(server.Router())
			t.Cleanup(web.Close)

			for _, list := range []struct {
				field, key string
				want       []string
			}{
				{"userOperations", "hash", wantOps},
				{"installedModules", "module", wantModules},
			} {
				t.Run(list.field, func(t *testing.T) {
					page := func(limit, offset int) recentPage {
						return queryRecentPage(t, web.URL+cfg.GraphQLPath, list.field, list.key,
							fmt.Sprintf("{limit: %d, offset: %d}", limit, offset))
					}

					var got []string
					for offset := 0; offset < total; offset += pageSize {
						p := page(pageSize, offset)
						require.Empty(t, p.codes)
						assert.Len(t, p.keys, min(pageSize, total-offset), "offset %d", offset)
						assert.Equal(t, len(p.keys), p.totalCount, "offset %d", offset)
						assert.Equal(t, offset+pageSize < total, p.hasNext, "offset %d", offset)
						assert.Equal(t, offset > 0, p.hasPrevious, "offset %d", offset)
						got = append(got, p.keys...)
					}
					assert.Equal(t, list.want, got, "pages concatenated equal the full list")

					got = nil
					for after := ""; ; {
						p := queryRecentPage(t, web.URL+cfg.GraphQLPath, list.field, list.key,
							fmt.Sprintf("{limit: %d, after: %q}", pageSize, after))
						require.Empty(t, p.codes)
						require.NotEmpty(t, p.keys, "a cursor leads to more entries")
						got = append(got, p.keys...)
						if after = p.endCursor; after == "" {
							break
						}
					}
					assert.Equal(t, list.want, got, "pages followed by cursor equal the full list")

					p := page(50, 200)
					assert.Equal(t, list.want[200:], p.keys)
					assert.False(t, p.hasNext, "the list ends exactly at the limit")

					p = page(100, 100)
					assert.Equal(t, list.want[100:200], p.keys)
					assert.True(t, p.hasNext)

					for _, offset := range []int{total, maxOffset} {
						p = page(pageSize, offset)
						require.Empty(t, p.codes, "offset %d", offset)
						assert.Empty(t, p.keys, "offset %d", offset)
						assert.False(t, p.hasNext, "offset %d", offset)
						assert.True(t, p.hasPrevious, "offset %d", offset)
					}

					assert.Equal(t, []string{"OFFSET_TOO_LARGE"}, page(pageSize, maxOffset+1).codes)
				})
			}
		})
	}
}

type recentPage struct {
	keys        []string
	totalCount  int
	hasNext     bool
	hasPrevious bool
	endCursor   string
	codes       []string
}

func queryRecentPage(t *testing.T, url, field, key, pagination string) recentPage {
	t.Helper()
	body, err := json.Marshal(map[string]string{"query": fmt.Sprintf(
		`{ %s(pagination: %s) { nodes { %s } totalCount pageInfo { hasNextPage hasPreviousPage endCursor } } }`,
		field, pagination, key)})
	require.NoError(t, err)
	res, err := http.Post(url, "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	var out struct {
		Data map[string]struct {
			Nodes      []map[string]string `json:"nodes"`
			TotalCount int                 `json:"totalCount"`
			PageInfo   struct {
				HasNextPage     bool   `json:"hasNextPage"`
				HasPreviousPage bool   `json:"hasPreviousPage"`
				EndCursor       string `json:"endCursor"`
			} `json:"pageInfo"`
		} `json:"data"`
		Errors []struct {
			Message    string `json:"message"`
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&out))
	var p recentPage
	for _, e := range out.Errors {
		p.codes = append(p.codes, e.Extensions.Code)
	}
	conn := out.Data[field]
	for _, n := range conn.Nodes {
		p.keys = append(p.keys, n[key])
	}
	p.totalCount, p.hasNext, p.hasPrevious = conn.TotalCount, conn.PageInfo.HasNextPage, conn.PageInfo.HasPreviousPage
	p.endCursor = conn.PageInfo.EndCursor
	return p
}
