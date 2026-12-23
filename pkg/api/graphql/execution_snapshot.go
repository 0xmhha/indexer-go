package graphql

import (
	"context"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/ast"
)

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
	var result *graphql.Result
	execute := func(ctx context.Context) error {
		ctx = h.schema.withLoaders(ctx) // inside the snapshot the loaders read
		result = graphql.Execute(graphql.ExecuteParams{Schema: schema, Root: (map[string]interface{})(nil), AST: doc, OperationName: name, Args: args, Context: ctx})
		return nil
	}
	if selectedReadOperation(doc, name) {
		if err := port.WithQuerySnapshot(ctx, h.schema.storage, execute); err != nil {
			return h.publicErrors(&graphql.Result{Errors: gqlerrors.FormatErrors(err)})
		}
	} else {
		_ = execute(ctx)
	}
	return h.publicErrors(result)
}

// maxLoggedErrors is how many refused errors of one request are logged.
const maxLoggedErrors = 10

// publicErrors is where the errors of an execution become what the client
// reads: a refused one answers publicerror.Internal and its cause is logged.
// Path, locations and extensions stay. One request logs at most
// maxLoggedErrors causes: the fields of a request usually fail for one reason.
func (h *Handler) publicErrors(result *graphql.Result) *graphql.Result {
	refused := 0
	for i, e := range result.Errors {
		original := e.OriginalError()
		if original == nil || publicerror.Allowed(original) {
			continue
		}
		result.Errors[i].Message = publicerror.Internal
		if refused++; refused > maxLoggedErrors {
			continue
		}
		// graphql-go's own wrappers hide the cause from errors.As.
		for wrapped, ok := original.(*gqlerrors.Error); ok && wrapped.OriginalError != nil; wrapped, ok = original.(*gqlerrors.Error) {
			original = wrapped.OriginalError
		}
		h.logger.Error("GraphQL request failed", zap.Any("path", e.Path), zap.Error(publicerror.Log(original)))
	}
	if refused > maxLoggedErrors {
		h.logger.Error("GraphQL request failed in more fields", zap.Int("fields", refused-maxLoggedErrors))
	}
	return result
}

// FreshSnapshotRequired prevents REST caches/singleflight from carrying data or
// a transaction context across an execution generation or request lifetime.
func (h *Handler) FreshSnapshotRequired() bool {
	policy, ok := h.schema.storage.(port.ExecutionSnapshotPolicy)
	return ok && policy.ExecutionSnapshotsEnabled()
}
