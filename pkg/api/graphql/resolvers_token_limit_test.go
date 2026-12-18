package graphql

import (
	"context"
	"fmt"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// tokenRecorder records the page or limit each token list resolver passes on.
type tokenRecorder struct {
	port.QueryStore
	port.TokenHolderIndexReader // satisfies the holder assertion; the methods used are overridden below
	port.OrphanReader           // satisfies the reorg assertion; GetReorgs is overridden below
	pages                       []port.Page
	limits                      []int
	reorgPages                  []port.Page
	seen                        map[string][]int // other fields: the limit or page limit each store call received
}

func (r *tokenRecorder) note(name string, limit int) {
	if r.seen == nil {
		r.seen = map[string][]int{}
	}
	r.seen[name] = append(r.seen[name], limit)
}

func (r *tokenRecorder) GetTopMiners(_ context.Context, limit int, _, _ uint64) ([]port.MinerStats, error) {
	r.note("topMiners", limit)
	return nil, nil
}

func (r *tokenRecorder) GetTopAddressesByGasUsed(_ context.Context, limit int, _, _ uint64) ([]port.AddressGasStats, error) {
	r.note("topAddressesByGasUsed", limit)
	return nil, nil
}

func (r *tokenRecorder) GetTopAddressesByTxCount(_ context.Context, limit int, _, _ uint64) ([]port.AddressActivityStats, error) {
	r.note("topAddressesByTxCount", limit)
	return nil, nil
}

func (r *tokenRecorder) GetRecentSetCodeAuthorizations(_ context.Context, limit int) ([]*port.SetCodeAuthorizationRecord, error) {
	r.note("recentSetCodeTransactions", limit/2) // the resolver reads twice the limit
	return nil, nil
}

func (r *tokenRecorder) Search(_ context.Context, _ string, _ []string, limit int) ([]port.SearchResult, error) {
	r.note("search", limit)
	return nil, nil
}

func (r *tokenRecorder) GetBlocksByTimeRange(_ context.Context, _, _ uint64, page port.Page) ([]*model.Block, string, error) {
	r.note("blocksByTimeRange", page.Limit)
	return nil, "", nil
}

func (r *tokenRecorder) GetBalanceHistory(_ context.Context, _ common.Address, _, _ uint64, page port.Page) ([]port.BalanceSnapshot, string, error) {
	r.note("balanceHistory", page.Limit)
	return nil, "", nil
}

func (r *tokenRecorder) GetReorgs(_ context.Context, page port.Page) ([]*port.Reorg, string, error) {
	r.reorgPages = append(r.reorgPages, page)
	return nil, "", nil
}

func (r *tokenRecorder) ListTokensByStandard(_ context.Context, _ port.TokenStandard, page port.Page) ([]*port.TokenMetadata, string, error) {
	r.pages = append(r.pages, page)
	return nil, "", nil
}

func (r *tokenRecorder) GetTokensCount(context.Context, port.TokenStandard) (int, error) {
	return 0, nil
}

func (r *tokenRecorder) SearchTokens(_ context.Context, _ string, limit int) ([]*port.TokenMetadata, error) {
	r.limits = append(r.limits, limit)
	return nil, nil
}

func (r *tokenRecorder) GetTokenHolders(_ context.Context, _ common.Address, page port.Page) ([]*port.TokenHolder, string, error) {
	r.pages = append(r.pages, page)
	return nil, "", nil
}

func (r *tokenRecorder) GetTokenHolderCount(context.Context, common.Address) (int, error) {
	return 0, nil
}

func tokenHandler(t *testing.T) (*Handler, *tokenRecorder) {
	t.Helper()
	rec := &tokenRecorder{QueryStore: newTestHandler(t).schema.storage}
	h, err := NewHandler(rec, zap.NewNop())
	require.NoError(t, err)
	return h, rec
}

// run executes query and fails on GraphQL errors.
func run(t *testing.T, h *Handler, query string) {
	t.Helper()
	out := limitResponse(t, h, jsonRequest(t, query, nil))
	require.Empty(t, out["errors"], query)
}

// TestTokenListsClampTheLimit: a limit of 0 or less, or a very large one, may
// not reach the store, which reads the whole index for a limit of 0 and
// returns what it is asked for otherwise.
func TestTokenListsClampTheLimit(t *testing.T) {
	const holder = `tokenHolders(token: "0x0000000000000000000000000000000000000001", pagination: {limit: %d}) { nodes { holderAddress } }`
	const list = `tokens(pagination: {limit: %d}) { nodes { address } }`
	for name, field := range map[string]string{"tokens": list, "tokenHolders": holder} {
		for limit, want := range map[int]int{
			0:                                   tokenListDefaultLimit,
			-1:                                  tokenListDefaultLimit,
			1000000:                             constants.DefaultMaxPaginationLimit,
			5:                                   5,
			constants.DefaultMaxPaginationLimit: constants.DefaultMaxPaginationLimit,
		} {
			t.Run(fmt.Sprintf("%s/limit %d", name, limit), func(t *testing.T) {
				h, rec := tokenHandler(t)
				run(t, h, "{ "+fmt.Sprintf(field, limit)+" }")
				require.Len(t, rec.pages, 1)
				assert.Equal(t, want, rec.pages[0].Limit)
			})
		}
	}
}

func TestTokenListsIgnoreNegativeOffset(t *testing.T) {
	h, rec := tokenHandler(t)
	run(t, h, `{ tokens(pagination: {limit: 5, offset: -7}) { nodes { address } } }`)
	require.Len(t, rec.pages, 1)
	assert.Zero(t, rec.pages[0].Offset)
}

func TestSearchTokensClampsTheLimit(t *testing.T) {
	for limit, want := range map[int]int{
		0:       constants.DefaultPaginationLimit,
		-3:      constants.DefaultPaginationLimit,
		1000000: constants.DefaultMaxPaginationLimit,
		7:       7,
	} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			h, rec := tokenHandler(t)
			run(t, h, fmt.Sprintf(`{ searchTokens(query: "usd", limit: %d) { address } }`, limit))
			require.Equal(t, []int{want}, rec.limits)
		})
	}
}

// TestSearchClampsTheLimit: the search field passes its limit to the store
// like searchTokens does, so it needs the same bounds.
func TestSearchClampsTheLimit(t *testing.T) {
	for limit, want := range map[int]int{
		0:       constants.DefaultPaginationLimit,
		-3:      constants.DefaultPaginationLimit,
		1000000: constants.DefaultMaxPaginationLimit,
		7:       7,
	} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			h, rec := tokenHandler(t)
			run(t, h, fmt.Sprintf(`{ search(query: "x", limit: %d) { type } }`, limit))
			require.Equal(t, []int{want}, rec.seen["search"])
		})
	}
}
