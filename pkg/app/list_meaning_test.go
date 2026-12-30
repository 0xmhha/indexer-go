package app

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// TestListFieldDescriptions requires every totalCount of the served schema to
// say what it counts, and the logs filter to say where a topic matches. A new
// type with a totalCount is added here with its meaning.
func TestListFieldDescriptions(t *testing.T) {
	const page = "Number of nodes in this page, not the number in the whole list."
	want := map[string]string{
		"BalanceHistoryConnection":           page,
		"BundlerStatsConnection":             page,
		"BurnEventConnection":                page,
		"ERC20TransferConnection":            page,
		"ERC721TransferConnection":           page,
		"FactoryStatsConnection":             page,
		"InstalledModuleConnection":          page,
		"InternalTransactionConnection":      page,
		"MintEventConnection":                page,
		"ModuleStatsConnection":              page,
		"NFTOwnershipConnection":             page,
		"PaymasterStatsConnection":           page,
		"ProposalConnection":                 page,
		"SetCodeAuthorizationConnection":     page,
		"SmartAccountConnection":             page,
		"UserOperationConnection":            page,
		"ValidatorSigningActivityConnection": page,
		"ValidatorSigningStatsConnection":    page,

		"EpochSummaryConnection":        "Number of recorded epochs, not only those in this page.",
		"TokenHolderConnection":         "Number of holders of the token, not only those in this page.",
		"TokenMetadataConnection":       "Number of tokens of the requested standard (of all tokens without one), not only those in this page.",
		"TopFeePayersResult":            "Number of unique fee payers in the block range, not only those returned.",
		"InternalTransactionsRPCResult": "Number of internal transactions of the transaction.",

		"BlockConnection": "Depends on the query. blocks: the latest indexed height plus one, whatever the number range, and 0 for a page past the end; " +
			"with a timestamp or miner filter, the number of nodes in this page. blocksByTimeRange: the number of nodes in this page.",
		"ContractCreationConnection": "Depends on the query. contracts: the number of indexed contracts. " +
			"contractsByCreator: the number of nodes in this page.",
		"LogConnection": "With a block range: the number of matching logs in the blocks read (see scannedThrough). " +
			"Without one: the matches found before the query stopped, a lower bound; with pagination.after it counts from the cursor.",
		"TransactionConnection": "Depends on the query. transactions without a from, to or type filter: the number of indexed transactions, " +
			"whatever the block range. transactions with one: the matches found, a lower bound when not every candidate was read, counted from the cursor with pagination.after. " +
			"transactionsByAddress and transactionsByAddressFiltered: the number of nodes in this page.",
	}

	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	h, err := graphql.NewHandlerWithOptions(st, zap.NewNop(), &graphql.HandlerOptions{RPCProxy: &rpcproxy.Proxy{}})
	require.NoError(t, err)
	result := h.ExecuteQuery(`{ __schema { types { name fields { name description } inputFields { name description } } } }`, nil)
	require.Empty(t, result.Errors)
	data, err := json.Marshal(result.Data)
	require.NoError(t, err)
	type described struct{ Name, Description string }
	var schema struct {
		Schema struct {
			Types []struct {
				Name        string
				Fields      []described
				InputFields []described
			}
		} `json:"__schema"`
	}
	require.NoError(t, json.Unmarshal(data, &schema))

	got := map[string]string{}
	topics := ""
	for _, typ := range schema.Schema.Types {
		for _, f := range typ.Fields {
			if f.Name == "totalCount" {
				got[typ.Name] = f.Description
			}
		}
		for _, f := range typ.InputFields {
			if typ.Name == "LogFilter" && f.Name == "topics" {
				topics = f.Description
			}
		}
	}
	assert.Equal(t, want, got)
	assert.Equal(t, "logs query: a log matches when any of these topics is at any of its positions. "+
		"logs subscription: the n-th entry is compared with the n-th topic of the log, and null matches any.", topics)
}
