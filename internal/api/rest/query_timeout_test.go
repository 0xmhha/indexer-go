package rest

import (
	"context"
	"net/http"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/stretchr/testify/assert"
)

type timedOutExecutor struct{ calls int }

func (e *timedOutExecutor) Execute(context.Context, string, map[string]interface{}) *graphql.Result {
	e.calls++
	return &graphql.Result{Errors: []gqlerrors.FormattedError{{Message: "limit", Extensions: map[string]interface{}{"code": "QUERY_TIMEOUT"}}}}
}

// A timed-out query is a 503 that nothing keeps.
func TestTimedOutQueryIsUnavailableAndNotKept(t *testing.T) {
	exec := &timedOutExecutor{}
	h := NewHandler(exec)
	for range 2 {
		rr := serve(h, http.MethodGet, "/v1/stats/miners", nil)
		assert.Equal(t, http.StatusServiceUnavailable, rr.Code)
		assert.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
		assert.Empty(t, rr.Header().Get("ETag"))
		assert.Contains(t, rr.Body.String(), "QUERY_TIMEOUT")
	}
	assert.Equal(t, 2, exec.calls)
}

// partialExecutor answers without an error although its context ended.
type partialExecutor struct{ end context.CancelFunc }

func (e partialExecutor) Execute(context.Context, string, map[string]interface{}) *graphql.Result {
	e.end()
	return &graphql.Result{Data: map[string]interface{}{"topMiners": []interface{}{}}}
}

// What an execution answers after its context ended may be incomplete.
func TestResultOfAnEndedExecutionIsNotAnswered(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	_, err := execute(ctx, partialExecutor{end: cancel}, endpoints["stats/miners"], nil)
	assert.ErrorIs(t, err, context.Canceled)
}
