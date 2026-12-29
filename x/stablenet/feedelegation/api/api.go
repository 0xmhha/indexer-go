// Package api serves StableNet fee delegation statistics over GraphQL. It
// registers its queries with the GraphQL extension registry when linked in,
// so the API package does not depend on it.
package api

import (
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/x/stablenet/feedelegation"
)

// Schema holds the resolvers of the fee delegation queries. stats is nil
// when the indexer's storage cannot serve them; the queries then fail.
// history is nil without storage; the time arguments are then ignored.
type Schema struct {
	history port.HistoricalReader
	stats   *feedelegation.Stats
	meta    *feedelegation.MetaStore // nil without key-value storage
	// failure is Extension.Failure: the error a resolver answers for a
	// failure, which is logged once.
	failure func(message string, err error, fields ...zap.Field) error
}

func init() {
	graphql.RegisterExtension("stablenet.fee_delegation", func(e *graphql.Extension) {
		s := &Schema{history: e.Storage(), failure: e.Failure}
		if stats, err := feedelegation.Open(e.Storage()); err == nil {
			s.stats = stats
		}
		if meta, err := feedelegation.OpenMetaStore(e.Storage()); err == nil {
			s.meta = meta
		}
		addQueries(e, s)
		// Each reads every block of its range.
		e.MarkStatistic("feeDelegationStats", "topFeePayers", "feePayerStats")
	})
}
