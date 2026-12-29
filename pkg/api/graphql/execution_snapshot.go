package graphql

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/location"
)

// errExecutionTimeLimit is the cancel cause of a query that reached
// Limits.MaxExecutionTime. It tells that end from the request's own.
var errExecutionTimeLimit = errors.New("execution time limit reached")

// msgQueryTimedOut is the log line of a query ended by the execution time limit.
const msgQueryTimedOut = "GraphQL query exceeded the execution time limit"

func validateExecutionDocument(schema *graphql.Schema, doc *ast.Document) graphql.ValidationResult {
	for _, definition := range doc.Definitions {
		if _, fragment := definition.(*ast.FragmentDefinition); fragment {
			result := graphql.ValidateDocument(schema, doc, []graphql.ValidationRuleFn{graphql.NoFragmentCyclesRule})
			if !result.IsValid {
				return result
			}
			break
		}
	}
	return graphql.ValidateDocument(schema, doc, nil)
}
func selectedReadOperation(doc *ast.Document, name string) bool {
	var selected *ast.OperationDefinition
	for _, definition := range doc.Definitions {
		op, ok := definition.(*ast.OperationDefinition)
		if !ok {
			continue
		}
		if name != "" {
			if op.Name != nil && op.Name.Value == name {
				selected = op
				break
			}
			continue
		}
		if selected != nil {
			return false
		}
		selected = op
	}
	return selected != nil && selected.Operation == "query"
}
func (h *Handler) executeParsed(ctx context.Context, schema graphql.Schema, doc *ast.Document, name string, args map[string]interface{}) *graphql.Result {
	execute := func(ctx context.Context, doc *ast.Document) *graphql.Result {
		ctx = h.schema.withLoaders(ctx) // inside the snapshot the loaders read
		return graphql.Execute(graphql.ExecuteParams{Schema: schema, Root: (map[string]interface{})(nil), AST: doc, OperationName: name, Args: args, Context: ctx})
	}
	if !selectedReadOperation(doc, name) {
		return h.publicErrors(execute(ctx, doc))
	}
	limit := h.limits.MaxExecutionTime
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, limit, errExecutionTimeLimit)
		defer cancel()
	}
	// The slot is taken before the snapshot: a waiting query holds no
	// connection.
	if h.schema.selectsStatistic(doc, name) {
		release, err := h.statistics.Acquire(ctx)
		if err != nil {
			return h.refused(ctx, err, limit)
		}
		defer release()
	}
	var split *nodeSplit
	if h.FreshSnapshotRequired() {
		split = h.schema.splitNodeFields(doc, name)
	}
	var result *graphql.Result
	var err error
	if split != nil {
		result, err = h.executeSplit(ctx, split, execute)
	} else {
		err = port.WithQuerySnapshot(ctx, h.schema.storage, func(ctx context.Context) error {
			result = execute(ctx, doc)
			return nil
		})
	}
	// Whatever the execution answered once the limit ended it is discarded:
	// a resolver may leave out what it could not read without an error.
	if errors.Is(context.Cause(ctx), errExecutionTimeLimit) {
		return h.timedOut(limit)
	}
	if err != nil {
		return h.publicErrors(&graphql.Result{Errors: gqlerrors.FormatErrors(err)})
	}
	return h.publicErrors(result)
}

// timedOut is the answer of a query ended by the execution time limit: one
// error and no data. It is logged once, without the query or its variables.
func (h *Handler) timedOut(limit time.Duration) *graphql.Result {
	h.logger.Warn(msgQueryTimedOut, zap.Duration("limit", limit))
	return &graphql.Result{Errors: []gqlerrors.FormattedError{{
		Message:    fmt.Sprintf("query exceeded the execution time limit of %s", limit),
		Locations:  []location.SourceLocation{},
		Extensions: map[string]interface{}{"code": constants.GraphQLCodeQueryTimeout, "limit": limit.String()},
	}}}
}

// maxLoggedErrors is how many refused errors of one request are logged.
const maxLoggedErrors = 10

// publicErrors is where the errors of an execution become what the client
// reads: a refused one answers publicerror.Internal and its cause is logged.
// Path, locations and extensions stay. One request logs at most
// maxLoggedErrors causes and names the rest by their resolvers' messages: the
// fields of a request usually fail for one reason.
func (h *Handler) publicErrors(result *graphql.Result) *graphql.Result {
	refused := 0
	var unlogged []string // the resolvers' messages of the causes left out
	for i, e := range result.Errors {
		original := e.OriginalError()
		if original == nil || publicerror.Allowed(original) {
			continue
		}
		result.Errors[i].Message = publicerror.Internal
		refused++
		// graphql-go's own wrappers hide the cause from errors.As.
		for wrapped, ok := original.(*gqlerrors.Error); ok && wrapped.OriginalError != nil; wrapped, ok = original.(*gqlerrors.Error) {
			original = wrapped.OriginalError
		}
		var failure *resolverFailure
		known := errors.As(original, &failure)
		if refused > maxLoggedErrors {
			if known && !slices.Contains(unlogged, failure.message) {
				unlogged = append(unlogged, failure.message)
			}
			continue
		}
		fields := []zap.Field{zap.Any("path", e.Path), zap.Error(publicerror.Log(original))}
		if known {
			fields = append(append(fields, zap.String("failure", failure.message)), failure.fields...)
		}
		h.logger.Error("GraphQL request failed", fields...)
	}
	if refused > maxLoggedErrors {
		h.logger.Error("GraphQL request failed in more fields", zap.Int("fields", refused-maxLoggedErrors), zap.Strings("failures", unlogged))
	}
	return result
}

// FreshSnapshotRequired prevents REST caches/singleflight from carrying data or
// a transaction context across an execution generation or request lifetime.
func (h *Handler) FreshSnapshotRequired() bool {
	policy, ok := h.schema.storage.(port.ExecutionSnapshotPolicy)
	return ok && policy.ExecutionSnapshotsEnabled()
}
