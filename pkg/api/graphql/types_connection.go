package graphql

import (
	"github.com/graphql-go/graphql"
)

// Page information and the connections of blocks, transactions and logs.

// pageInfoType is shared by every schema: extension packages hold it in
// package-level types, and a schema refuses two types of one name.
var pageInfoType = sharedObject(graphql.ObjectConfig{
	Name: "PageInfo",
	Fields: graphql.Fields{
		"hasNextPage": &graphql.Field{
			Type: graphql.NewNonNull(graphql.Boolean),
		},
		"hasPreviousPage": &graphql.Field{
			Type: graphql.NewNonNull(graphql.Boolean),
		},
		"startCursor": &graphql.Field{
			Type: graphql.String,
		},
		"endCursor": &graphql.Field{
			Type: graphql.String,
		},
	},
})

// initConnectionTypes initializes connection/pagination types
func (r *TypeRegistry) initConnectionTypes() {
	// BlockConnection type
	r.blockConnectionType = r.newObject(graphql.ObjectConfig{
		Name: "BlockConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.blockType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
				Description: "Depends on the query. blocks: the latest indexed height plus one, whatever the number range, and 0 for a page past the end; " +
					"with a timestamp or miner filter, the number of nodes in this page. blocksByTimeRange: the number of nodes in this page.",
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	// BlockRangeResult type for efficient bulk data transfer
	r.blockRangeResultType = r.newObject(graphql.ObjectConfig{
		Name: "BlockRangeResult",
		Fields: graphql.Fields{
			"blocks": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.blockType))),
				Description: "List of blocks in the range",
			},
			"startNumber": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Start block number in the result",
			},
			"endNumber": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "End block number in the result",
			},
			"count": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of blocks returned",
			},
			"hasMore": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether there are more blocks after endNumber",
			},
			"latestHeight": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Latest known block height for sync status",
			},
		},
	})

	// TransactionConnection type
	r.transactionConnectionType = r.newObject(graphql.ObjectConfig{
		Name: "TransactionConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.transactionType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
				Description: "Depends on the query. transactions without a from, to or type filter: the number of indexed transactions, " +
					"whatever the block range. transactions with one: the matches found, a lower bound when not every candidate was read, counted from the cursor with pagination.after. " +
					"transactionsByAddress and transactionsByAddressFiltered: the number of nodes in this page.",
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
			"scannedThrough": &graphql.Field{
				Type:        bigIntType,
				Description: "Set when the query did not read every block it covers: a range longer than 10,000 blocks is cut to its newest blocks, and a query without a range stops after 10,000 blocks when no index serves its filter and the page is not full. The lowest block read; older matches need blockNumberTo below it.",
			},
		},
	})

	// LogConnection type
	r.logConnectionType = r.newObject(graphql.ObjectConfig{
		Name: "LogConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.logType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
				Description: "With a block range: the number of matching logs in the blocks read (see scannedThrough). " +
					"Without one: the matches found before the query stopped, a lower bound; with pagination.after it counts from the cursor.",
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
			"scannedThrough": &graphql.Field{
				Type:        bigIntType,
				Description: "Set when the query did not read every block it covers: a range longer than 10,000 blocks is cut to its oldest blocks, and a query without a range stops after 10,000 blocks when no filter is given and the page is not full. The highest block read; later matches need blockNumberFrom above it.",
			},
		},
	})
}
