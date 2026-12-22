package graphql

import (
	"github.com/graphql-go/graphql"
)

// Types for chain reorganizations and the blocks they removed (orphans).

func (r *TypeRegistry) initReorgTypes() {
	r.blockRefType = r.newObject(graphql.ObjectConfig{
		Name:        "BlockRef",
		Description: "A block identified by number and hash",
		Fields: graphql.Fields{
			"number": &graphql.Field{Type: graphql.NewNonNull(bigIntType)},
			"hash":   &graphql.Field{Type: graphql.NewNonNull(hashType)},
		},
	})

	r.reorgType = r.newObject(graphql.ObjectConfig{
		Name:        "Reorg",
		Description: "A chain reorganization the indexer rolled back",
		Fields: graphql.Fields{
			"id": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Sequence number, increasing in the order reorganizations happened",
			},
			"forkNumber": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Newest block both branches share",
			},
			"forkHash": &graphql.Field{Type: graphql.NewNonNull(hashType)},
			"oldHead": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Indexed height before the rollback",
			},
			"depth": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Number of blocks rolled back",
			},
			"removedBlocks": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.blockRefType))),
				Description: "Rolled-back blocks, newest first; query them with orphanedBlock",
			},
			"detectedAt": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Unix time the rollback happened",
			},
		},
	})

	r.orphanedBlockType = r.newObject(graphql.ObjectConfig{
		Name:        "OrphanedBlock",
		Description: "A block removed from the canonical chain by a reorganization, as it was indexed",
		Fields: graphql.Fields{
			"block": &graphql.Field{Type: graphql.NewNonNull(r.blockType)},
			"receipts": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.receiptType))),
				Description: "Receipts in transaction order",
			},
			"reorg": &graphql.Field{
				Type:        r.reorgType,
				Description: "The reorganization that removed the block",
			},
		},
	})

	r.orphanedTransactionType = r.newObject(graphql.ObjectConfig{
		Name:        "OrphanedTransaction",
		Description: "A transaction of a removed block",
		Fields: graphql.Fields{
			"transaction": &graphql.Field{Type: graphql.NewNonNull(r.transactionType)},
			"receipt":     &graphql.Field{Type: r.receiptType},
			"block": &graphql.Field{
				Type:        graphql.NewNonNull(r.blockRefType),
				Description: "The removed block that held it",
			},
			"reorgId": &graphql.Field{Type: graphql.NewNonNull(bigIntType)},
			"reincludedIn": &graphql.Field{
				Type:        r.blockRefType,
				Description: "The canonical block holding the transaction now, if it was included again",
			},
		},
	})
}
