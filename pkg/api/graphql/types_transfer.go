package graphql

import (
	"github.com/graphql-go/graphql"
)

// ERC-20 and ERC-721 transfer and NFT ownership types, and the connections of the address indexing lists.

// initTokenTypes initializes GraphQL types for token transfers (ERC20, ERC721)
func (r *TypeRegistry) initTokenTypes() {
	// ERC20Transfer type
	r.erc20TransferType = r.newObject(graphql.ObjectConfig{
		Name: "ERC20Transfer",
		Fields: graphql.Fields{
			"contractAddress": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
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
			"transactionHash": &graphql.Field{
				Type: graphql.NewNonNull(hashType),
			},
			"blockNumber": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"logIndex": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"timestamp": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
		},
	})

	// ERC721Transfer type
	r.erc721TransferType = r.newObject(graphql.ObjectConfig{
		Name: "ERC721Transfer",
		Fields: graphql.Fields{
			"contractAddress": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"from": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"to": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"tokenId": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"transactionHash": &graphql.Field{
				Type: graphql.NewNonNull(hashType),
			},
			"blockNumber": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
			"logIndex": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"timestamp": &graphql.Field{
				Type: graphql.NewNonNull(bigIntType),
			},
		},
	})

	// NFTOwnership type
	r.nftOwnershipType = r.newObject(graphql.ObjectConfig{
		Name:        "NFTOwnership",
		Description: "Represents an NFT owned by an address",
		Fields: graphql.Fields{
			"contractAddress": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "NFT contract address",
			},
			"tokenId": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Token ID",
			},
			"owner": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Owner address",
			},
		},
	})

	// Connection types
	r.contractCreationConnectionType = r.newObject(graphql.ObjectConfig{
		Name: "ContractCreationConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.contractCreationType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
				Description: "Depends on the query. contracts: the number of indexed contracts. " +
					"contractsByCreator: the number of nodes in this page.",
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	r.internalTransactionConnectionType = r.newObject(graphql.ObjectConfig{
		Name: "InternalTransactionConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.internalTransactionType)),
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: PageCountDescription,
			},
			"collected": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Boolean),
				Description: "Always false: this list is not known to be complete, " +
					"so an empty list does not mean there were no internal calls.",
				Resolve: func(graphql.ResolveParams) (interface{}, error) { return false, nil },
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	r.erc20TransferConnectionType = r.newObject(graphql.ObjectConfig{
		Name: "ERC20TransferConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.erc20TransferType)),
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: PageCountDescription,
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	r.erc721TransferConnectionType = r.newObject(graphql.ObjectConfig{
		Name: "ERC721TransferConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.erc721TransferType)),
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: PageCountDescription,
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	// NFTOwnershipConnection type
	r.nftOwnershipConnectionType = r.newObject(graphql.ObjectConfig{
		Name:        "NFTOwnershipConnection",
		Description: "Paginated list of NFTs owned by an address",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.nftOwnershipType)),
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: PageCountDescription,
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})
}
