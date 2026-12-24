package graphql

import (
	"github.com/graphql-go/graphql"
)

// Input types for filtering and pagination.
var (
	// Input types
	blockFilterType                 *graphql.InputObject
	transactionFilterType           *graphql.InputObject
	logFilterType                   *graphql.InputObject
	paginationInputType             *graphql.InputObject
	historicalTransactionFilterType *graphql.InputObject
	transactionDirectionEnum        *graphql.Enum
)

// initInputTypes initializes GraphQL input types for filtering and pagination
func initInputTypes() {
	// Input types
	blockFilterType = sharedInput(graphql.InputObjectConfig{
		Name: "BlockFilter",
		Fields: graphql.InputObjectConfigFieldMap{
			"numberFrom": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"numberTo": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"timestampFrom": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"timestampTo": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"miner": &graphql.InputObjectFieldConfig{
				Type: addressType,
			},
		},
	})

	transactionFilterType = sharedInput(graphql.InputObjectConfig{
		Name: "TransactionFilter",
		Fields: graphql.InputObjectConfigFieldMap{
			"blockNumberFrom": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"blockNumberTo": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"from": &graphql.InputObjectFieldConfig{
				Type: addressType,
			},
			"to": &graphql.InputObjectFieldConfig{
				Type: addressType,
			},
			"type": &graphql.InputObjectFieldConfig{
				Type: graphql.Int,
			},
		},
	})

	logFilterType = sharedInput(graphql.InputObjectConfig{
		Name: "LogFilter",
		Fields: graphql.InputObjectConfigFieldMap{
			"address": &graphql.InputObjectFieldConfig{
				Type: addressType,
			},
			"topics": &graphql.InputObjectFieldConfig{
				Type: graphql.NewList(hashType),
				Description: "logs query: a log matches when any of these topics is at any of its positions. " +
					"logs subscription: the n-th entry is compared with the n-th topic of the log, and null matches any.",
			},
			"blockNumberFrom": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"blockNumberTo": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
		},
	})

	paginationInputType = sharedInput(graphql.InputObjectConfig{
		Name: "PaginationInput",
		Fields: graphql.InputObjectConfigFieldMap{
			"limit": &graphql.InputObjectFieldConfig{
				Type: graphql.Int,
			},
			"offset": &graphql.InputObjectFieldConfig{
				Type:        graphql.Int,
				Description: "Items to skip from the start; costs time proportional to the offset. Ignored when after is set.",
			},
			"after": &graphql.InputObjectFieldConfig{
				Type:        graphql.String,
				Description: "Continue after the page that returned this cursor (pageInfo.endCursor); the same cost at any depth.",
			},
		},
	})

	transactionDirectionEnum = sharedEnum(graphql.EnumConfig{
		Name:        "TransactionDirection",
		Description: "Transaction direction filter",
		Values: graphql.EnumValueConfigMap{
			"SENT": &graphql.EnumValueConfig{
				Value:       "SENT",
				Description: "Transactions sent from the address",
			},
			"RECEIVED": &graphql.EnumValueConfig{
				Value:       "RECEIVED",
				Description: "Transactions received by the address",
			},
			"ALL": &graphql.EnumValueConfig{
				Value:       "ALL",
				Description: "All transactions (sent and received)",
			},
		},
	})

	historicalTransactionFilterType = sharedInput(graphql.InputObjectConfig{
		Name: "HistoricalTransactionFilter",
		Fields: graphql.InputObjectConfigFieldMap{
			"fromBlock": &graphql.InputObjectFieldConfig{
				Type: graphql.NewNonNull(bigIntType),
			},
			"toBlock": &graphql.InputObjectFieldConfig{
				Type: graphql.NewNonNull(bigIntType),
			},
			"minValue": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"maxValue": &graphql.InputObjectFieldConfig{
				Type: bigIntType,
			},
			"txType": &graphql.InputObjectFieldConfig{
				Type: graphql.Int,
			},
			"successOnly": &graphql.InputObjectFieldConfig{
				Type: graphql.Boolean,
			},
			"isFeeDelegated": &graphql.InputObjectFieldConfig{
				Type:        graphql.Boolean,
				Description: "Filter by fee delegation status",
			},
			"methodId": &graphql.InputObjectFieldConfig{
				Type:        graphql.String,
				Description: "Filter by function selector (first 4 bytes of input data)",
			},
			"minGasUsed": &graphql.InputObjectFieldConfig{
				Type:        bigIntType,
				Description: "Filter by minimum gas used",
			},
			"maxGasUsed": &graphql.InputObjectFieldConfig{
				Type:        bigIntType,
				Description: "Filter by maximum gas used",
			},
			"direction": &graphql.InputObjectFieldConfig{
				Type:        transactionDirectionEnum,
				Description: "Filter by transaction direction (overrides txType)",
			},
			"fromTime": &graphql.InputObjectFieldConfig{
				Type:        bigIntType,
				Description: "Start time filter (Unix timestamp, overrides fromBlock)",
			},
			"toTime": &graphql.InputObjectFieldConfig{
				Type:        bigIntType,
				Description: "End time filter (Unix timestamp, overrides toBlock)",
			},
		},
	})
}
