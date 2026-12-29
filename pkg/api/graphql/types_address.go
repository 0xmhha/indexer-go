package graphql

import (
	"github.com/graphql-go/graphql"
)

// Address indexing types: contract creations, internal transactions, address overview.

// initAddressIndexingTypes initializes GraphQL types for address indexing
func (r *TypeRegistry) initAddressIndexingTypes() {
	// ========== Address Indexing Types ==========

	// ContractCreation type
	r.contractCreationType = r.newObject(graphql.ObjectConfig{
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
	r.addressOverviewType = r.newObject(graphql.ObjectConfig{
		Name: "AddressOverview",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"isContract": &graphql.Field{
				Type:    graphql.NewNonNull(graphql.Boolean),
				Resolve: resolveDeferrable,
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
				Type: r.contractCreationType,
			},
			"verificationInfo": &graphql.Field{
				Type: r.contractVerificationType,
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
				Resolve:     resolveDeferrable,
			},
			"nonce": &graphql.Field{
				Type:        bigIntType,
				Description: "Current nonce (transaction count) from RPC",
				Resolve:     resolveDeferrable,
			},
			"isToken": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether the address is a token contract",
			},
			"tokenMetadata": &graphql.Field{
				Type:        r.tokenMetadataType,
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
	r.internalTransactionType = r.newObject(graphql.ObjectConfig{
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
				Description: "Value the call names. A call that failed or ran under a failed caller keeps it " +
					"and moved nothing: see reverted.",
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
			"callValue": &graphql.Field{
				Type:        bigIntType,
				Description: "Value of the call; null for a call without one (STATICCALL), where value is 0.",
			},
			"target": &graphql.Field{
				Type:        addressType,
				Description: "Called or created address; null for a creation that made no contract, where to is the zero address.",
			},
			"reverted": &graphql.Field{
				Type:        graphql.Boolean,
				Description: "The call or one of its callers failed. Null when not read from call frames.",
			},
			"ancestorReverted": &graphql.Field{
				Type:        graphql.Boolean,
				Description: "One of its callers failed. Null when not read from call frames.",
			},
		},
	})
}
