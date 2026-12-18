package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// proposalReads counts the reads of the proposal list.
type proposalReads struct {
	richMock
	reads atomic.Int32
}

func (m *proposalReads) GetProposals(ctx context.Context, c common.Address, s sc.ProposalStatus, limit, offset int) ([]*sc.Proposal, error) {
	m.reads.Add(1)
	return m.richMock.GetProposals(ctx, c, s, limit, offset)
}

// TestStablenetExtensionOffsetOverCap: the chain's own list queries and
// methods are bound by api.max_offset like the built-in ones.
func TestStablenetExtensionOffsetOverCap(t *testing.T) {
	const cap = 10000

	t.Run("graphql", func(t *testing.T) {
		store := &proposalReads{}
		h, err := graphql.NewHandlerWithOptions(store, zap.NewNop(), &graphql.HandlerOptions{Limits: graphql.Limits{MaxOffset: cap}})
		require.NoError(t, err)
		run := func(offset int) map[string]interface{} {
			body, _ := json.Marshal(map[string]interface{}{"query": `query($p: PaginationInput) { proposals(pagination: $p) { totalCount } }`,
				"variables": map[string]interface{}{"p": map[string]interface{}{"limit": 1, "offset": offset}}})
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(w, req)
			var out map[string]interface{}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
			return out
		}
		out := run(cap + 1)
		errs, _ := out["errors"].([]interface{})
		require.NotEmpty(t, errs, "%v", out)
		ext := errs[0].(map[string]interface{})["extensions"].(map[string]interface{})
		assert.Equal(t, "OFFSET_TOO_LARGE", ext["code"])
		assert.Zero(t, store.reads.Load(), "the store was not read")

		out = run(cap)
		assert.Empty(t, out["errors"], "%v", out)
		assert.EqualValues(t, 1, store.reads.Load())
	})

	t.Run("jsonrpc", func(t *testing.T) {
		store := &proposalReads{}
		s := jsonrpc.NewServer(store, zap.NewNop())
		defer s.Close()
		s.SetMaxOffset(cap)
		params := func(offset string) json.RawMessage {
			return json.RawMessage(`{"contract":"0x0000000000000000000000000000000000000001","limit":1,"offset":` + offset + `}`)
		}
		_, rpcErr := s.HandleMethodDirect(context.Background(), "getProposals", params("10001"))
		require.NotNil(t, rpcErr)
		assert.Equal(t, jsonrpc.InvalidParams, rpcErr.Code)
		assert.Zero(t, store.reads.Load(), "the store was not read")

		_, rpcErr = s.HandleMethodDirect(context.Background(), "getProposals", params("10000"))
		assert.Nil(t, rpcErr)
		assert.EqualValues(t, 1, store.reads.Load())
	})
}
