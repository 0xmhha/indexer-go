package graphql

import (
	"github.com/graphql-go/graphql"
)

// WithTokenMetadataQueries adds token metadata queries to the schema builder
func (b *SchemaBuilder) WithTokenMetadataQueries() *SchemaBuilder {
	s := b.schema

	b.queries["tokenMetadata"] = &graphql.Field{
		Type:        b.types.tokenMetadataType,
		Description: "Get token metadata by contract address",
		Args: graphql.FieldConfigArgument{
			"address": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
		},
		Resolve: s.resolveTokenMetadata,
	}

	b.queries["tokens"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.types.tokenMetadataConnectionType),
		Description: "List tokens with optional standard filter and pagination",
		Args: graphql.FieldConfigArgument{
			"standard": &graphql.ArgumentConfig{
				Type:        tokenStandardEnumType,
				Description: "Filter by token standard (ERC20, ERC721, ERC1155)",
			},
			"pagination": &graphql.ArgumentConfig{
				Type: paginationInputType,
			},
		},
		Resolve: s.resolveTokens,
	}

	b.queries["searchTokens"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(b.types.tokenMetadataType))),
		Description: "Search tokens by name or symbol",
		Args: graphql.FieldConfigArgument{
			"query": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "Search query (matches name or symbol prefix)",
			},
			"limit": &graphql.ArgumentConfig{
				Type:        graphql.Int,
				Description: "Maximum number of results (default: 10)",
			},
		},
		Resolve: s.resolveSearchTokens,
	}

	b.queries["tokenCount"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.Int),
		Description: "Get token count by standard",
		Args: graphql.FieldConfigArgument{
			"standard": &graphql.ArgumentConfig{
				Type:        tokenStandardEnumType,
				Description: "Filter by token standard (optional)",
			},
		},
		Resolve: s.resolveTokenCount,
	}

	return b
}

// holderDataNote says where the answers of the holder queries come from.
const holderDataNote = "Computed from ERC-20 Transfer events by the token.holders feature, which must be enabled; without it the answer is empty."

// WithTokenHolderQueries adds token holder queries to the schema builder
func (b *SchemaBuilder) WithTokenHolderQueries() *SchemaBuilder {
	s := b.schema

	b.queries["tokenHolders"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.types.tokenHolderConnectionType),
		Description: "Get token holders sorted by balance (descending). " + holderDataNote,
		Args: graphql.FieldConfigArgument{
			"token": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
			"pagination": &graphql.ArgumentConfig{
				Type: paginationInputType,
			},
		},
		Resolve: s.resolveTokenHolders,
	}

	b.queries["tokenHolderCount"] = &graphql.Field{
		Type:        graphql.NewNonNull(graphql.Int),
		Description: "Get the number of unique holders for a token. " + holderDataNote,
		Args: graphql.FieldConfigArgument{
			"token": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
		},
		Resolve: s.resolveTokenHolderCount,
	}

	b.queries["tokenBalance"] = &graphql.Field{
		Type:        graphql.NewNonNull(bigIntType),
		Description: "Get the balance of a specific holder for a token. " + holderDataNote,
		Args: graphql.FieldConfigArgument{
			"token": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
			"holder": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(addressType),
				Description: "Holder address",
			},
		},
		Resolve: s.resolveTokenBalance,
	}

	b.queries["tokenHolderStats"] = &graphql.Field{
		Type:        b.types.tokenHolderStatsType,
		Description: "Get aggregate statistics for a token. " + holderDataNote,
		Args: graphql.FieldConfigArgument{
			"token": &graphql.ArgumentConfig{
				Type:        graphql.NewNonNull(addressType),
				Description: "Token contract address",
			},
		},
		Resolve: s.resolveTokenHolderStats,
	}

	return b
}
