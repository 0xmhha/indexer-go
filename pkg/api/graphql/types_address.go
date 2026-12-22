package graphql

import (
	"github.com/graphql-go/graphql"
)

// Address indexing types: contract creations, internal transactions, address overview.
var (
	// System contract types

	// Address indexing types
	contractCreationType    *graphql.Object
	addressOverviewType     *graphql.Object
	internalTransactionType *graphql.Object
)

// initAddressIndexingTypes initializes GraphQL types for address indexing
func initAddressIndexingTypes() {
	// ========== Address Indexing Types ==========

	// ContractCreation type
	contractCreationType = graphql.NewObject(graphql.ObjectConfig{
		Name: "ContractCreation",
		Fields: graphql.Fields{
			"contractAddress": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"name": &graphql.Field{
				Type: graphql.String, // nullable - only available if contract is verified
			},
			"creator": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"transactionHash": &graphql.Field{
				Type: graphql.NewNonNull(hashType),
			},
			"blockNumber": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"timestamp": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"bytecodeSize": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
		},
	})

	// AddressOverview type - comprehensive summary of an address
	addressOverviewType = graphql.NewObject(graphql.ObjectConfig{
		Name: "AddressOverview",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"isContract": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Boolean),
			},
			"balance": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"transactionCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"sentCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"receivedCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"internalTxCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"erc20TokenCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"erc721TokenCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"contractInfo": &graphql.Field{
				Type: contractCreationType,
			},
			"verificationInfo": &graphql.Field{
				Type: contractVerificationType,
			},
			"firstSeen": &graphql.Field{
				Type: bigIntType,
			},
			"lastSeen": &graphql.Field{
				Type: bigIntType,
			},
			// New fields for enhanced address overview
			"currentBalance": &graphql.Field{
				Type:        bigIntType,
				Description: "Current balance from RPC (real-time)",
			},
			"nonce": &graphql.Field{
				Type:        bigIntType,
				Description: "Current nonce (transaction count) from RPC",
			},
			"isToken": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether the address is a token contract",
			},
			"tokenMetadata": &graphql.Field{
				Type:        tokenMetadataType,
				Description: "Token metadata if the address is a token contract",
			},
			// EIP-7702 SetCode fields
			"hasDelegation": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether the address has an active EIP-7702 delegation",
			},
			"delegationTarget": &graphql.Field{
				Type:        addressType,
				Description: "Target address of EIP-7702 delegation (if any)",
			},
			"asAuthorityCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of times this address was used as SetCode authority",
			},
			"asTargetCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of times this address was used as SetCode target",
			},
		},
	})

	// InternalTransaction type
	internalTransactionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "InternalTransaction",
		Fields: graphql.Fields{
			"transactionHash": &graphql.Field{
				Type: graphql.NewNonNull(hashType),
			},
			"blockNumber": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"index": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"type": &graphql.Field{
				Type: graphql.NewNonNull(graphql.String),
			},
			"from": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"to": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"value": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"gas": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"gasUsed": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"input": &graphql.Field{
				Type: graphql.NewNonNull(bytesType),
			},
			"output": &graphql.Field{
				Type: graphql.NewNonNull(bytesType),
			},
			"error": &graphql.Field{
				Type: graphql.String,
			},
			"depth": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
		},
	})
}
