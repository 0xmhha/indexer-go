// Package api serves StableNet system contract data (minting, burning,
// governance, blacklist) over GraphQL and JSON-RPC. It registers its
// queries, the systemContractEvents subscription and its methods with the
// API registries when linked in, so the API packages do not depend on it.
package api

import (
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// Schema holds the resolvers of the system contract queries. storage is
// nil when the indexer's storage cannot hold system contract data; the
// queries then fail.
type Schema struct {
	storage sc.SystemContractReader
	logger  *zap.Logger
	// failure is Extension.Failure: the error a resolver answers for a
	// failure, which is logged once.
	failure func(message string, err error, fields ...zap.Field) error
}

func newSchema(s any, logger *zap.Logger) *Schema {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Schema{storage: readerOf(s, logger), logger: logger}
}

// readerOf returns the system contract reader of the indexer's storage: the
// storage itself when it serves system contract data, otherwise a store over
// its key-value access, or nil. Over a storage that reads blocks, records
// stored without a time are answered with their block's (timedReader).
func readerOf(s any, logger *zap.Logger) sc.SystemContractReader {
	reader, ok := s.(sc.SystemContractReader)
	if !ok {
		store, err := sc.Open(s, logger)
		if err != nil {
			return nil
		}
		reader = store
	}
	if blocks, ok := s.(blockSource); ok {
		return timedReader{SystemContractReader: reader, blocks: blocks}
	}
	return reader
}

func init() {
	initTypes()
	registerSubscriptions()
	registerMethods()
	registerV2Methods()
	graphql.RegisterExtension(sc.KeyspaceOwner, func(e *graphql.Extension) {
		s := newSchema(e.Storage(), e.Logger())
		s.failure = e.Failure
		addQueries(e, s)
		addSubscription(e)
	})
}
