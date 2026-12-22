package graphql

import (
	"github.com/graphql-go/graphql"
)

// ERC-20 and ERC-721 transfer and NFT ownership types, and the connections of the address indexing lists.
var (
	erc20TransferType                 *graphql.Object
	erc721TransferType                *graphql.Object
	nftOwnershipType                  *graphql.Object
	contractCreationConnectionType    *graphql.Object
	internalTransactionConnectionType *graphql.Object
	erc20TransferConnectionType       *graphql.Object
	erc721TransferConnectionType      *graphql.Object
	nftOwnershipConnectionType        *graphql.Object
)

// initTokenTypes initializes GraphQL types for token transfers (ERC20, ERC721)
func initTokenTypes() {
	// ERC20Transfer type
	erc20TransferType = graphql.NewObject(graphql.ObjectConfig{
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
	erc721TransferType = graphql.NewObject(graphql.ObjectConfig{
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
	nftOwnershipType = graphql.NewObject(graphql.ObjectConfig{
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
	contractCreationConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "ContractCreationConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(contractCreationType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	internalTransactionConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "InternalTransactionConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(internalTransactionType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	erc20TransferConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "ERC20TransferConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(erc20TransferType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	erc721TransferConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name: "ERC721TransferConnection",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(erc721TransferType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})

	// NFTOwnershipConnection type
	nftOwnershipConnectionType = graphql.NewObject(graphql.ObjectConfig{
		Name:        "NFTOwnershipConnection",
		Description: "Paginated list of NFTs owned by an address",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(nftOwnershipType)),
			},
			"totalCount": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Int),
			},
			"pageInfo": &graphql.Field{
				Type: graphql.NewNonNull(pageInfoType),
			},
		},
	})
}
