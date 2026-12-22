package graphql

import (
	"github.com/graphql-go/graphql"
)

// Page information and the connections of blocks, transactions and logs.
var (
	// PageInfo type
	pageInfoType *graphql.Object

	// BlockConnection type
	blockConnectionType *graphql.Object

	// BlockRangeResult type for efficient bulk data transfer
	blockRangeResultType *graphql.Object

	// TransactionConnection type
	transactionConnectionType *graphql.Object

	// LogConnection type
	logConnectionType *graphql.Object
)

// initConnectionTypes initializes connection/pagination types
func initConnectionTypes() {
	// PageInfo type
	pageInfoType = graphql.NewObject(graphql.ObjectConfig{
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

	// BlockConnection type
	blockConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "BlockConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(blockType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	// BlockRangeResult type for efficient bulk data transfer
	blockRangeResultType = graphql.NewObject(graphql.ObjectConfig{
		Name: "BlockRangeResult",
		Fields: graphql.Fields{
			"blocks": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(blockType))),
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
	transactionConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "TransactionConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(transactionType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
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
	logConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "LogConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(logType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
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
