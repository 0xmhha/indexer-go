package graphql

import (
	"github.com/graphql-go/graphql"
)

// tokenStandardEnumType is the token standard enum, shared by every schema.
var tokenStandardEnumType = sharedEnum(graphql.EnumConfig{
	Name:        "TokenStandard",
	Description: "Token standard enum (ERC20, ERC721, ERC1155)",
	Values: graphql.EnumValueConfigMap{
		"UNKNOWN": &graphql.EnumValueConfig{
			Value:       "UNKNOWN",
			Description: "Unknown token standard",
		},
		"ERC20": &graphql.EnumValueConfig{
			Value:       "ERC20",
			Description: "ERC-20 fungible token",
		},
		"ERC721": &graphql.EnumValueConfig{
			Value:       "ERC721",
			Description: "ERC-721 non-fungible token",
		},
		"ERC1155": &graphql.EnumValueConfig{
			Value:       "ERC1155",
			Description: "ERC-1155 multi-token",
		},
	},
})

// initTokenMetadataTypes initializes token metadata types (for contract metadata, not transfers)
func (r *TypeRegistry) initTokenMetadataTypes() {
	// Token metadata type
	r.tokenMetadataType = r.newObject(graphql.ObjectConfig{
		Name:        "TokenMetadata",
		Description: "Token metadata representing cached information about a token contract",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
			"standard": &graphql.Field{
				Type:        graphql.NewNonNull(tokenStandardEnumType),
				Description: "Detected token standard",
			},
			"name": &graphql.Field{
				Type:        graphql.String,
				Description: "Token name (from name() function)",
			},
			"symbol": &graphql.Field{
				Type:        graphql.String,
				Description: "Token symbol (from symbol() function)",
			},
			"decimals": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of decimals (ERC20 only, 0 for NFTs)",
			},
			"totalSupply": &graphql.Field{
				Type:        bigIntType,
				Description: "Total supply (ERC20 only)",
			},
			"baseURI": &graphql.Field{
				Type:        graphql.String,
				Description: "Base URI for token metadata (ERC721/ERC1155)",
			},
			"detectedAt": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Block height when the token was first detected",
			},
			"createdAt": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "Timestamp when metadata was created (RFC3339 format)",
			},
			"updatedAt": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "Timestamp when metadata was last updated (RFC3339 format)",
			},
			"supportsERC165": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether the contract supports ERC-165 interface detection",
			},
			"supportsMetadata": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether the contract supports metadata extension",
			},
			"supportsEnumerable": &graphql.Field{
				Type:        graphql.Boolean,
				Description: "Whether ERC721 contract supports enumerable extension",
			},
		},
	})

	// Token metadata connection type for pagination
	r.tokenMetadataConnectionType = r.newObject(graphql.ObjectConfig{
		Name:        "TokenMetadataConnection",
		Description: "Token metadata connection for pagination",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.tokenMetadataType))),
				Description: "List of token metadata",
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of tokens of the requested standard (of all tokens without one), not only those in this page.",
			},
			"pageInfo": &graphql.Field{
				Type:        graphql.NewNonNull(pageInfoType),
				Description: "Page info",
			},
		},
	})

	// ========== Token Holder Types ==========

	// Token holder type
	r.tokenHolderType = r.newObject(graphql.ObjectConfig{
		Name:        "TokenHolder",
		Description: "Token holder with balance information",
		Fields: graphql.Fields{
			"tokenAddress": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
			"holderAddress": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Holder address",
			},
			"balance": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Token balance",
			},
			"lastUpdatedBlock": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Block number when balance was last updated",
			},
		},
	})

	// Token holder connection type for pagination
	r.tokenHolderConnectionType = r.newObject(graphql.ObjectConfig{
		Name:        "TokenHolderConnection",
		Description: "Token holder connection for pagination",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.tokenHolderType))),
				Description: "List of token holders",
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of holders of the token, not only those in this page.",
			},
			"pageInfo": &graphql.Field{
				Type:        graphql.NewNonNull(pageInfoType),
				Description: "Page info",
			},
		},
	})

	// Token holder stats type
	r.tokenHolderStatsType = r.newObject(graphql.ObjectConfig{
		Name:        "TokenHolderStats",
		Description: "Aggregate statistics for a token",
		Fields: graphql.Fields{
			"tokenAddress": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
			"holderCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of unique holders",
			},
			"transferCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Total number of transfers",
			},
			"lastActivityBlock": &graphql.Field{
				Type:        bigIntType,
				Description: "Block number of last transfer activity",
			},
		},
	})
}
