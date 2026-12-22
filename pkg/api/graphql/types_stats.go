package graphql

import (
	"github.com/graphql-go/graphql"
)

// Statistics, analytics and search result types.
var (
	// Analytics types
	minerStatsType           *graphql.Object
	tokenBalanceType         *graphql.Object
	gasStatsType             *graphql.Object
	addressGasStatsType      *graphql.Object
	networkMetricsType       *graphql.Object
	addressActivityStatsType *graphql.Object
	searchResultType         *graphql.Object
	addressStatsType         *graphql.Object
)

// initStatsTypes initializes GraphQL types for statistics and analytics
func initStatsTypes() {
	// MinerStats type
	minerStatsType = graphql.NewObject(graphql.ObjectConfig{
		Name: "MinerStats",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"blockCount": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"lastBlockNumber": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"lastBlockTime": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Timestamp of the last block mined",
			},
			"percentage": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Float),
				Description: "Percentage of total blocks mined in the range",
			},
			"totalRewards": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total mining rewards (transaction fees) in Wei",
			},
		},
	})

	// TokenBalance type
	tokenBalanceType = graphql.NewObject(graphql.ObjectConfig{
		Name: "TokenBalance",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "The token contract address",
			},
			"tokenType": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "Token standard (ERC20, ERC721, ERC1155)",
			},
			"balance": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Token balance (for ERC20) or count (for NFTs)",
			},
			"tokenId": &graphql.Field{
				Type:        graphql.String,
				Description: "Token ID for ERC721/ERC1155, empty for ERC20",
			},
			"name": &graphql.Field{
				Type:        graphql.String,
				Description: "Token name (e.g., 'Wrapped Ether')",
			},
			"symbol": &graphql.Field{
				Type:        graphql.String,
				Description: "Token symbol (e.g., 'WETH')",
			},
			"decimals": &graphql.Field{
				Type:        graphql.Int,
				Description: "Number of decimals (for ERC20 only)",
			},
			"metadata": &graphql.Field{
				Type:        graphql.String,
				Description: "Additional token metadata as JSON string",
			},
		},
	})

	// SearchResult type
	searchResultType = graphql.NewObject(graphql.ObjectConfig{
		Name:        "SearchResult",
		Description: "Unified search result across blocks, transactions, and addresses",
		Fields: graphql.Fields{
			"type": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "Type of result: block, transaction, address, or contract",
			},
			"value": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "The matched value (hash, address, or block number)",
			},
			"label": &graphql.Field{
				Type:        graphql.String,
				Description: "Human-readable display label",
			},
			"metadata": &graphql.Field{
				Type:        graphql.String,
				Description: "Additional metadata as JSON string",
			},
		},
	})

	// GasStats type
	gasStatsType = graphql.NewObject(graphql.ObjectConfig{
		Name: "GasStats",
		Fields: graphql.Fields{
			"totalGasUsed": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total gas used in the range",
			},
			"totalGasLimit": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total gas limit in the range",
			},
			"averageGasUsed": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Average gas used per block",
			},
			"averageGasPrice": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Average gas price",
			},
			"blockCount": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Number of blocks in the range",
			},
			"transactionCount": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Number of transactions in the range",
			},
		},
	})

	// AddressGasStats type
	addressGasStatsType = graphql.NewObject(graphql.ObjectConfig{
		Name: "AddressGasStats",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "The address",
			},
			"totalGasUsed": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total gas used by this address",
			},
			"transactionCount": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Number of transactions",
			},
			"averageGasPerTx": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Average gas per transaction",
			},
			"totalFeesPaid": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total fees paid (gas * gasPrice)",
			},
		},
	})

	// NetworkMetrics type
	networkMetricsType = graphql.NewObject(graphql.ObjectConfig{
		Name: "NetworkMetrics",
		Fields: graphql.Fields{
			"tps": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Float),
				Description: "Transactions per second",
			},
			"blockTime": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Float),
				Description: "Average block time in seconds",
			},
			"totalBlocks": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total number of blocks",
			},
			"totalTransactions": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total number of transactions",
			},
			"averageBlockSize": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Average block size in gas",
			},
			"timePeriod": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Time period for this metric (in seconds)",
			},
		},
	})

	// AddressActivityStats type
	addressActivityStatsType = graphql.NewObject(graphql.ObjectConfig{
		Name: "AddressActivityStats",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "The address",
			},
			"transactionCount": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total number of transactions",
			},
			"totalGasUsed": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total gas used",
			},
			"lastActivityBlock": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Most recent block with activity",
			},
			"firstActivityBlock": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "First block with activity",
			},
		},
	})

	// AddressStats type
	addressStatsType = graphql.NewObject(graphql.ObjectConfig{
		Name:        "AddressStats",
		Description: "Aggregated statistics for an address",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"totalTransactions": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"sentCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"receivedCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"successCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"failedCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"totalGasUsed": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"totalGasCost": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"totalValueSent": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"totalValueReceived": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"contractInteractionCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"uniqueAddressCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"firstTransactionTimestamp": &graphql.Field{
				Type: bigIntType,
			},
			"lastTransactionTimestamp": &graphql.Field{
				Type: bigIntType,
			},
		},
	})
}
