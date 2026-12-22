package graphql

import (
	"github.com/graphql-go/graphql"
)

// EIP-7702 SetCode types.
var (
	// EIP-7702 SetCode types
	setCodeAuthBaseType                *graphql.Object // SetCodeAuthorization (basic, for Transaction.authorizationList)
	setCodeAuthorizationType           *graphql.Object // SetCodeAuthorizationWithTx (extended, with tx context)
	setCodeAuthorizationConnectionType *graphql.Object
	addressSetCodeInfoType             *graphql.Object
)

// initSetCodeTypes initializes GraphQL types for EIP-7702 SetCode transactions
func initSetCodeTypes() {
	// SetCodeAuthorization base type (used in Transaction.authorizationList)
	setCodeAuthBaseType = graphql.NewObject(graphql.ObjectConfig{
		Name:        "SetCodeAuthorization",
		Description: "EIP-7702 SetCode authorization entry",
		Fields: graphql.Fields{
			"chainId": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Chain ID for replay protection",
			},
			"address": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Delegate target contract address",
			},
			"nonce": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Authorization nonce",
			},
			"yParity": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Y parity of signature (0 or 1)",
			},
			"r": &graphql.Field{
				Type:        graphql.NewNonNull(bytesType),
				Description: "R signature value",
			},
			"s": &graphql.Field{
				Type:        graphql.NewNonNull(bytesType),
				Description: "S signature value",
			},
			"authority": &graphql.Field{
				Type:        addressType,
				Description: "Recovered signer address (authority who signed this authorization)",
			},
		},
	})

	// Add authorizationList field to Transaction type
	transactionType.AddFieldConfig("authorizationList", &graphql.Field{
		Type:        graphql.NewList(graphql.NewNonNull(setCodeAuthBaseType)),
		Description: "Authorization list for EIP-7702 SetCode transactions (type 0x04)",
	})

	// SetCodeAuthorization type with transaction reference
	setCodeAuthorizationType = graphql.NewObject(graphql.ObjectConfig{
		Name:        "SetCodeAuthorizationWithTx",
		Description: "EIP-7702 SetCode authorization with transaction context",
		Fields: graphql.Fields{
			"txHash": &graphql.Field{
				Type:        graphql.NewNonNull(hashType),
				Description: "Transaction hash containing this authorization",
			},
			"blockNumber": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Block number",
			},
			"blockHash": &graphql.Field{
				Type:        graphql.NewNonNull(hashType),
				Description: "Block hash",
			},
			"transactionIndex": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Transaction index in block",
			},
			"authorizationIndex": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Index of this authorization in the transaction's authorization list",
			},
			"chainId": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Chain ID for replay protection",
			},
			"address": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Target address that will have code installed (delegation source)",
			},
			"nonce": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Nonce of the authorizer account",
			},
			"yParity": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Y parity of signature (0 or 1)",
			},
			"r": &graphql.Field{
				Type:        graphql.NewNonNull(bytesType),
				Description: "R signature value",
			},
			"s": &graphql.Field{
				Type:        graphql.NewNonNull(bytesType),
				Description: "S signature value",
			},
			"authority": &graphql.Field{
				Type:        addressType,
				Description: "Recovered signer address (authority who signed this authorization)",
			},
			"applied": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether this authorization was successfully applied",
			},
			"error": &graphql.Field{
				Type:        graphql.String,
				Description: "Error message if authorization was not applied",
			},
			"timestamp": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Block timestamp",
			},
		},
	})

	// SetCodeAuthorizationConnection for pagination
	setCodeAuthorizationConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name:        "SetCodeAuthorizationConnection",
		Description: "Paginated list of SetCode authorizations",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(setCodeAuthorizationType))),
				Description: "List of SetCode authorizations",
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Total count of matching authorizations",
			},
			"pageInfo": &graphql.Field{
				Type:        graphql.NewNonNull(pageInfoType),
				Description: "Pagination information",
			},
		},
	})

	// AddressSetCodeInfo type for SetCode-specific address information
	addressSetCodeInfoType = graphql.NewObject(graphql.ObjectConfig{
		Name:        "AddressSetCodeInfo",
		Description: "EIP-7702 SetCode information for an address",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "The address being queried",
			},
			"hasDelegation": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether this address currently has an active delegation",
			},
			"delegationTarget": &graphql.Field{
				Type:        addressType,
				Description: "Current delegation target address (if hasDelegation is true)",
			},
			"asTargetCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of times this address received delegation (as target)",
			},
			"asAuthorityCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of times this address signed authorization (as authority)",
			},
			"lastActivityBlock": &graphql.Field{
				Type:        bigIntType,
				Description: "Block number of most recent SetCode activity",
			},
			"lastActivityTimestamp": &graphql.Field{
				Type:        bigIntType,
				Description: "Timestamp of most recent SetCode activity",
			},
		},
	})

}
