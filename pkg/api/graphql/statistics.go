package graphql

// Query fields that read and decode the blocks or records of a range or of the
// whole chain, not of a page, are statistics. A field that only counts rows is
// not. A query operation that selects one takes a
// slot of the chain's gate (HandlerOptions.Statistics) before it opens its
// query snapshot. They are marked where they are defined (markStatistic,
// Extension.MarkStatistic).

import (
	"context"
	"errors"
	"time"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/location"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
)

// msgQueryRefused is the log line of a query refused because every statistic
// slot stayed taken.
const msgQueryRefused = "GraphQL statistic query refused: too many are running"

// markStatistic marks query fields as statistics.
func (s *Schema) markStatistic(names ...string) {
	if s.statistics == nil {
		s.statistics = map[string]bool{}
	}
	for _, name := range names {
		s.statistics[name] = true
	}
}

// selectsStatistic reports whether the selected operation of doc selects a
// statistic field, directly or through fragments. Directives are not
// evaluated: a selected field counts.
func (s *Schema) selectsStatistic(doc *ast.Document, name string) bool {
	if len(s.statistics) == 0 {
		return false
	}
	fragments := map[string]*ast.FragmentDefinition{}
	var operation *ast.OperationDefinition
	for _, definition := range doc.Definitions {
		switch d := definition.(type) {
		case *ast.FragmentDefinition:
			if d.Name != nil {
				fragments[d.Name.Value] = d
			}
		case *ast.OperationDefinition:
			if operation == nil && (name == "" || d.Name != nil && d.Name.Value == name) {
				operation = d
			}
		}
	}
	if operation == nil {
		return false
	}
	selected := false
	eachField(operation.SelectionSet, fragments, map[string]bool{}, func(f *ast.Field) {
		selected = selected || s.statistics[fieldName(f)]
	})
	return selected
}

// refused is the answer of a statistic query that got no slot: err is from
// apimiddleware.StatisticGate.Acquire, limit the execution time of the query.
func (h *Handler) refused(ctx context.Context, err error, limit time.Duration) *graphql.Result {
	var busy *apimiddleware.StatisticsBusyError
	switch {
	case errors.Is(context.Cause(ctx), errExecutionTimeLimit):
		return h.timedOut(limit)
	case errors.As(err, &busy):
		h.logger.Debug(msgQueryRefused)
		return &graphql.Result{Errors: []gqlerrors.FormattedError{{
			Message:    busy.Error(),
			Locations:  []location.SourceLocation{},
			Extensions: busy.Extensions(),
		}}}
	default: // the request's own end: the client left
		return h.publicErrors(&graphql.Result{Errors: gqlerrors.FormatErrors(err)})
	}
}
