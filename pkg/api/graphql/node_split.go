package graphql

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/ast"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// A query that holds a query snapshot (port.ExecutionSnapshotPolicy) holds a
// database connection, so its node fields wait until the snapshot is closed.
// Query fields that only ask the node are marked where they are defined
// (markNodeQuery) and run in a second execution after the snapshot closed.
// Fields of a database object that ask the node are marked the same way
// (markNodeSubfields) and resolve with resolveDeferrable: they answer a
// placeholder, and nodeReads asks the node afterwards. A query field whose
// database answer the node completes (markNodeCompleted) runs in both: the
// first run reads the database and answers a placeholder, the second completes
// what was read. Every other field, including every extension field, runs
// inside the snapshot and must not call the node.

// Keys of the extension that tells which height the database part of a split
// answer was read at.
const (
	extSnapshot       = "snapshot"
	extSnapshotHeight = "height"
)

// msgSnapshotHeightUnread is the log line of a split answer that leaves the
// height out because reading it failed.
const msgSnapshotHeightUnread = "failed to read the height of a GraphQL query snapshot"

// markNodeQuery marks a query field that asks the node and reads no snapshot.
func (s *Schema) markNodeQuery(name string) {
	if s.nodeQueries == nil {
		s.nodeQueries = map[string]bool{}
	}
	s.nodeQueries[name] = true
}

// markNodeSubfields marks the fields of the object the query field name
// returns that ask the node.
func (s *Schema) markNodeSubfields(name string, fields ...string) {
	if s.nodeSubfields == nil {
		s.nodeSubfields = map[string]map[string]bool{}
	}
	set := map[string]bool{}
	for _, f := range fields {
		set[f] = true
	}
	s.nodeSubfields[name] = set
}

// markNodeCompleted marks a query field that runs in both parts. Its resolver
// tells them apart with deferredReads and completedReads. Without a proxy it
// is an ordinary database field.
func (s *Schema) markNodeCompleted(name string) {
	if s.nodeCompleted == nil {
		s.nodeCompleted = map[string]bool{}
	}
	s.nodeCompleted[name] = true
}

// completedByNode reports whether the query field name runs in both parts.
func (s *Schema) completedByNode(name string) bool { return s.rpcProxy != nil && s.nodeCompleted[name] }

// nodeSplit is a query operation that asks the node, as two documents: the
// database fields and the node fields. Both keep the nodes of the request's
// document, so names, order, directives and error locations are its own.
type nodeSplit struct {
	// database is nil when the operation selects node fields only.
	database *ast.Document
	// node is nil when only fields of database objects ask the node.
	node *ast.Document
}

// splitNodeFields returns the split of the selected query operation of doc,
// nil when it selects no field that asks the node. Directives are not
// evaluated here: both documents keep them for the execution.
func (s *Schema) splitNodeFields(doc *ast.Document, name string) *nodeSplit {
	if len(s.nodeQueries) == 0 && len(s.nodeSubfields) == 0 && len(s.nodeCompleted) == 0 {
		return nil
	}
	fragments := map[string]*ast.FragmentDefinition{}
	selected := -1
	for i, definition := range doc.Definitions {
		switch d := definition.(type) {
		case *ast.FragmentDefinition:
			if d.Name != nil {
				fragments[d.Name.Value] = d
			}
		case *ast.OperationDefinition:
			if selected < 0 && (name == "" || d.Name != nil && d.Name.Value == name) {
				selected = i
			}
		}
	}
	if selected < 0 {
		return nil
	}
	operation, ok := doc.Definitions[selected].(*ast.OperationDefinition)
	if !ok {
		return nil
	}

	var node, database, deferred bool
	eachField(operation.SelectionSet, fragments, map[string]bool{}, func(f *ast.Field) {
		field := fieldName(f)
		if s.nodeQueries[field] {
			node = true
			return
		}
		database = true
		node = node || s.completedByNode(field)
		// The fields of database objects ask the node only with a proxy.
		if sub := s.nodeSubfields[field]; sub != nil && s.rpcProxy != nil {
			eachField(f.SelectionSet, fragments, map[string]bool{}, func(f *ast.Field) {
				deferred = deferred || sub[fieldName(f)]
			})
		}
	})
	if !node && !deferred {
		return nil
	}

	split := &nodeSplit{}
	keep := func(want func(field string) bool) *ast.Document {
		return filterRootFields(doc, selected, operation, fragments, func(f *ast.Field) bool { return want(fieldName(f)) })
	}
	if database {
		split.database = keep(func(field string) bool { return !s.nodeQueries[field] })
	}
	if node {
		split.node = keep(func(field string) bool { return s.nodeQueries[field] || s.completedByNode(field) })
	}
	return split
}

func fieldName(f *ast.Field) string {
	if f.Name == nil {
		return ""
	}
	return f.Name.Value
}

// eachField calls visit for the fields of set, through its fragments, each
// named fragment once.
func eachField(set *ast.SelectionSet, fragments map[string]*ast.FragmentDefinition, seen map[string]bool, visit func(*ast.Field)) {
	if set == nil {
		return
	}
	for _, selection := range set.Selections {
		switch s := selection.(type) {
		case *ast.Field:
			visit(s)
		case *ast.InlineFragment:
			eachField(s.SelectionSet, fragments, seen, visit)
		case *ast.FragmentSpread:
			if s.Name == nil || seen[s.Name.Value] {
				continue
			}
			seen[s.Name.Value] = true
			if f := fragments[s.Name.Value]; f != nil {
				eachField(f.SelectionSet, fragments, seen, visit)
			}
		}
	}
}

// filterRootFields returns doc with only the root fields of the selected
// operation that keep accepts. The fragments spread at the root are on the
// query type, which no field returns, so filtering their definitions changes
// nothing below the root. doc itself is not changed.
func filterRootFields(doc *ast.Document, selected int, operation *ast.OperationDefinition, fragments map[string]*ast.FragmentDefinition, keep func(*ast.Field) bool) *ast.Document {
	rootFragments := map[*ast.FragmentDefinition]*ast.FragmentDefinition{}
	var filter func(set *ast.SelectionSet) *ast.SelectionSet
	filter = func(set *ast.SelectionSet) *ast.SelectionSet {
		if set == nil {
			return nil
		}
		out := *set
		out.Selections = make([]ast.Selection, 0, len(set.Selections))
		for _, selection := range set.Selections {
			switch s := selection.(type) {
			case *ast.Field:
				if keep(s) {
					out.Selections = append(out.Selections, s)
				}
			case *ast.InlineFragment:
				inline := *s
				inline.SelectionSet = filter(s.SelectionSet)
				out.Selections = append(out.Selections, &inline)
			case *ast.FragmentSpread:
				out.Selections = append(out.Selections, s)
				if s.Name == nil {
					continue
				}
				f := fragments[s.Name.Value]
				if f == nil || rootFragments[f] != nil {
					continue
				}
				filtered := *f
				rootFragments[f] = &filtered // before filtering: a fragment is filtered once
				filtered.SelectionSet = filter(f.SelectionSet)
			}
		}
		return &out
	}
	root := *operation
	root.SelectionSet = filter(operation.SelectionSet)

	out := *doc
	out.Definitions = make([]ast.Node, len(doc.Definitions))
	for i, definition := range doc.Definitions {
		out.Definitions[i] = definition
		if f, ok := definition.(*ast.FragmentDefinition); ok && rootFragments[f] != nil {
			out.Definitions[i] = rootFragments[f]
		}
	}
	out.Definitions[selected] = &root
	return &out
}

// nodeRead identifies a value of a database object that the node is asked
// for.
type nodeRead struct {
	address, field string
}

// deferredValue is what a property of a database object answers inside a
// snapshot instead of asking the node.
type deferredValue struct {
	read nodeRead
	// placeholder is what the field answers until the node was asked. It
	// must be a value the field's type accepts.
	placeholder interface{}
	// ask reads the value from the node.
	ask func(context.Context) interface{}
}

// nodeReads collects the deferred values of one request with where they go in
// the answer. graphql-go may answer an ended context while resolvers still
// run, so it is locked.
type nodeReads struct {
	mu      sync.Mutex
	pending []pendingRead
	// complete holds, by response name, what a field marked with
	// markNodeCompleted answers once the snapshot is closed.
	complete map[string]func(context.Context) interface{}
}

type pendingRead struct {
	path  []interface{}
	value deferredValue
}

type nodeReadsKey struct{}

type completedReadsKey struct{}

// deferredReads is the request's collector, nil outside a split query.
func deferredReads(ctx context.Context) *nodeReads {
	r, _ := ctx.Value(nodeReadsKey{}).(*nodeReads)
	return r
}

// completedReads is the collector of the first part while the second runs,
// nil otherwise.
func completedReads(ctx context.Context) *nodeReads {
	r, _ := ctx.Value(completedReadsKey{}).(*nodeReads)
	return r
}

// completeLater records how the field at p is completed.
func (r *nodeReads) completeLater(p graphql.ResolveParams, complete func(context.Context) interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.complete == nil {
		r.complete = map[string]func(context.Context) interface{}{}
	}
	r.complete[responseName(p)] = complete
}

// completed answers the field at p from what the first part read.
func (r *nodeReads) completed(p graphql.ResolveParams) (interface{}, error) {
	r.mu.Lock()
	complete := r.complete[responseName(p)]
	r.mu.Unlock()
	if complete == nil {
		return nil, fmt.Errorf("%s was not read", responseName(p))
	}
	return complete(p.Context), nil
}

// responseName is the name of a query field in the answer.
func responseName(p graphql.ResolveParams) string {
	name, _ := p.Info.Path.Key.(string)
	return name
}

// resolveDeferrable is the resolver of a field marked with
// markNodeSubfields: the default one, which also records where a deferred
// value goes.
func resolveDeferrable(p graphql.ResolveParams) (interface{}, error) {
	v, err := graphql.DefaultResolveFn(p)
	deferred, ok := v.(deferredValue)
	if !ok {
		return v, err
	}
	if r := deferredReads(p.Context); r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.pending = append(r.pending, pendingRead{path: p.Info.Path.AsArray(), value: deferred})
	}
	return deferred.placeholder, err
}

// fill asks the node for the deferred values that are part of data and puts
// them in. Each address and field is asked once. It stops when ctx ends.
func (r *nodeReads) fill(ctx context.Context, data interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	asked := map[nodeRead]interface{}{}
	for _, p := range r.pending {
		last := len(p.path) - 1
		object, ok := valueAt(data, p.path[:last]).(map[string]interface{})
		key, isKey := p.path[last].(string)
		if !ok || !isKey {
			continue // an error nulled the object
		}
		value, done := asked[p.value.read]
		if !done {
			if ctx.Err() != nil {
				return
			}
			value = p.value.ask(ctx)
			asked[p.value.read] = value
		}
		object[key] = value
	}
}

// valueAt is the value of an answer's data at path, nil when there is none.
func valueAt(data interface{}, path []interface{}) interface{} {
	for _, step := range path {
		switch s := step.(type) {
		case string:
			object, _ := data.(map[string]interface{})
			data = object[s]
		case int:
			list, _ := data.([]interface{})
			if s < 0 || s >= len(list) {
				return nil
			}
			data = list[s]
		}
	}
	return data
}

// logDropped logs the failures of a database part that is not answered.
func (h *Handler) logDropped(database *graphql.Result) {
	if database != nil {
		h.publicErrors(database)
	}
}

// executeSplit answers a query that asks the node: the database fields from
// one snapshot, then, with the snapshot closed, the node. The answer is that
// of one execution, with extensions.snapshot.height for the database part.
func (h *Handler) executeSplit(ctx context.Context, split *nodeSplit, execute func(context.Context, *ast.Document) *graphql.Result) (*graphql.Result, error) {
	reads := &nodeReads{}
	var database *graphql.Result
	var height *uint64
	if split.database != nil {
		err := port.WithQuerySnapshot(ctx, h.schema.storage, func(ctx context.Context) error {
			database = execute(context.WithValue(ctx, nodeReadsKey{}, reads), split.database)
			if database.Data == nil {
				return nil
			}
			// The answer leaves the extension out without a height. A store
			// may have none yet, and a request that ended is no failure.
			latest, err := h.schema.storage.GetLatestHeight(ctx)
			switch {
			case err == nil:
				height = &latest
			case !errors.Is(err, port.ErrNotFound) && ctx.Err() == nil:
				h.logger.Warn(msgSnapshotHeightUnread, zap.Error(publicerror.Log(err)))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		// No data: the request was refused as a whole, or a field that may
		// not be null failed.
		if database.Data == nil {
			return database, nil
		}
	}
	// The request can end between the parts; the node is then not asked.
	if err := ctx.Err(); err != nil {
		h.logDropped(database)
		return &graphql.Result{Errors: gqlerrors.FormatErrors(err)}, nil
	}
	var node *graphql.Result
	if split.node != nil {
		node = execute(context.WithValue(ctx, completedReadsKey{}, reads), split.node)
		if node.Data == nil || database == nil {
			h.logDropped(database)
			return node, nil
		}
	}
	reads.fill(ctx, database.Data)
	if err := ctx.Err(); err != nil {
		h.logDropped(database)
		return &graphql.Result{Errors: gqlerrors.FormatErrors(err)}, nil
	}
	if node != nil {
		merge(database, node)
	}
	if height != nil {
		database.Extensions = map[string]interface{}{
			extSnapshot: map[string]interface{}{extSnapshotHeight: strconv.FormatUint(*height, 10)},
		}
	}
	return database, nil
}

// merge adds the node part's root fields and errors to the database part's.
// A response name in both is that of a field the node part completed:
// validation refuses one name for two fields.
func merge(database, node *graphql.Result) {
	data, ok := database.Data.(map[string]interface{})
	nodeData, nodeOK := node.Data.(map[string]interface{})
	if ok && nodeOK {
		for name, value := range nodeData {
			data[name] = value
		}
	}
	database.Errors = append(database.Errors, node.Errors...)
}
