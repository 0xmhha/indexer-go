package graphql

import (
	"maps"

	"github.com/graphql-go/graphql"
)

// WithSubscriptions adds GraphQL subscriptions
func (b *SchemaBuilder) WithSubscriptions() *SchemaBuilder {
	b.subscriptions["newBlock"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.types.blockType),
		Description: "Subscribe to new blocks as they are indexed",
	}
	b.subscriptions["newTransaction"] = &graphql.Field{
		Type: graphql.NewNonNull(b.types.transactionType),
		Args: graphql.FieldConfigArgument{
			argFilter: &graphql.ArgumentConfig{Type: transactionSubscriptionFilterType},
		},
		Description: "Subscribe to new transactions as they are indexed",
	}
	b.subscriptions["newPendingTransactions"] = &graphql.Field{
		Type: graphql.NewNonNull(b.types.transactionType),
		Args: graphql.FieldConfigArgument{
			"limit": &graphql.ArgumentConfig{
				Type: graphql.Int,
			},
		},
		Description: "Subscribe to new pending transactions (if available)",
	}
	b.subscriptions["logs"] = &graphql.Field{
		Type: graphql.NewNonNull(b.types.logType),
		Args: graphql.FieldConfigArgument{
			"filter": &graphql.ArgumentConfig{
				Type: graphql.NewNonNull(logFilterType),
			},
		},
		Description: "Subscribe to new logs matching a filter",
	}

	b.subscriptions["reorg"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.types.reorgType),
		Description: "Subscribe to chain reorganizations the indexer rolled back. Logs of the removed blocks follow on the logs subscription with removed: true; the removed blocks stay queryable with orphanedBlock",
	}

	b.subscriptions["chainConfig"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.chainConfigType()),
		Description: "Subscribe to chain configuration changes",
	}
	b.subscriptions["validatorSet"] = &graphql.Field{
		Type:        graphql.NewNonNull(b.validatorSetType()),
		Description: "Subscribe to validator set changes",
	}

	return b
}

// transactionSubscriptionFilterType is the filter of newTransaction: the
// members the subscription reads, which are not those of the transactions
// query's TransactionFilter.
var transactionSubscriptionFilterType = sharedInput(graphql.InputObjectConfig{
	Name: "TransactionSubscriptionFilter",
	Fields: graphql.InputObjectConfigFieldMap{
		"from":      &graphql.InputObjectFieldConfig{Type: graphql.NewList(graphql.NewNonNull(graphql.String))},
		"to":        &graphql.InputObjectFieldConfig{Type: graphql.NewList(graphql.NewNonNull(graphql.String))},
		"fromBlock": &graphql.InputObjectFieldConfig{Type: graphql.String},
		"toBlock":   &graphql.InputObjectFieldConfig{Type: graphql.String},
	},
})

func (b *SchemaBuilder) chainConfigType() *graphql.Object {
	return b.types.newObject(graphql.ObjectConfig{
		Name:        "ChainConfigChange",
		Description: "A change of a chain configuration parameter",
		Fields: graphql.Fields{
			"blockNumber": &graphql.Field{Type: graphql.NewNonNull(bigIntType)},
			"blockHash":   &graphql.Field{Type: graphql.NewNonNull(hashType)},
			"parameter":   &graphql.Field{Type: graphql.NewNonNull(graphql.String)},
			"oldValue":    &graphql.Field{Type: graphql.NewNonNull(graphql.String), Description: "JSON encoded"},
			"newValue":    &graphql.Field{Type: graphql.NewNonNull(graphql.String), Description: "JSON encoded"},
		},
	})
}

func (b *SchemaBuilder) validatorSetType() *graphql.Object {
	return b.types.newObject(graphql.ObjectConfig{
		Name:        "ValidatorSetChange",
		Description: "A change of the validator set",
		Fields: graphql.Fields{
			"blockNumber":      &graphql.Field{Type: graphql.NewNonNull(bigIntType)},
			"blockHash":        &graphql.Field{Type: graphql.NewNonNull(hashType)},
			"changeType":       &graphql.Field{Type: graphql.NewNonNull(graphql.String), Description: "added, removed or updated"},
			"validator":        &graphql.Field{Type: graphql.NewNonNull(addressType)},
			"validatorSetSize": &graphql.Field{Type: graphql.NewNonNull(graphql.Int)},
			"validatorInfo":    &graphql.Field{Type: graphql.String},
		},
	})
}

// prepareSubscriptions gives every subscription field of the schema, the
// extensions' included, the fromSequence argument and the resolver that
// reads its arguments when a client subscribes. It runs once, after the
// extensions.
func (b *SchemaBuilder) prepareSubscriptions() {
	for name, field := range b.subscriptions {
		prepared := *field
		prepared.Args = maps.Clone(field.Args)
		if prepared.Args == nil {
			prepared.Args = graphql.FieldConfigArgument{}
		}
		if _, ok := prepared.Args[argFromSequence]; !ok {
			prepared.Args[argFromSequence] = &graphql.ArgumentConfig{
				Type:        bigIntType,
				Description: "Deliver the kept events from this change stream sequence, then live ones",
			}
		}
		prepared.Resolve = subscriptionResolver(field.Resolve)
		b.subscriptions[name] = &prepared
	}
}
