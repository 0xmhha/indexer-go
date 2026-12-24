package graphql

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// TestSubscriptionFailuresAnswerFixedMessage: a subscription filter that fails
// with another library's error answers the fixed text over the WebSocket, and
// the server logs the cause.
func TestSubscriptionFailuresAnswerFixedMessage(t *testing.T) {
	const field = "failingSubscriptionForTest"
	foreign := &url.Error{Op: "Get", URL: "http://placeholder-host/placeholder-path", Err: errors.New("refused")}
	RegisterSubscription(field, SubscriptionSpec{
		EventType: events.EventTypeBlock,
		Filter: func(vars map[string]interface{}) (*events.Filter, error) {
			switch vars["kind"] {
			case "foreign":
				return nil, fmt.Errorf("filter: %w", foreign)
			case "input":
				return nil, publicerror.Input(fmt.Errorf("filter: %w", foreign))
			default:
				return nil, errors.New("invalid filter")
			}
		},
	})
	for kind, want := range map[string]string{
		"foreign": `[{"message":"internal error"}]`,
		"input":   `[{"message":"filter: Get \"http://placeholder-host/placeholder-path\": refused"}]`,
		"ours":    `[{"message":"invalid filter"}]`,
	} {
		t.Run(kind, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			_, _, srv := newLimitServer(t, false, zap.New(core))
			conn := requireAccepted(t, srv.URL)
			require.NoError(t, conn.WriteJSON(map[string]any{"id": "1", "type": "subscribe", "payload": map[string]any{
				"query": "subscription { " + field + " }", "variables": map[string]any{"kind": kind},
			}}))
			var answer wsMsg
			require.NoError(t, conn.ReadJSON(&answer))
			assert.Equal(t, "error", answer.Type)
			assert.JSONEq(t, want, string(answer.Payload))
			if kind == "foreign" {
				assert.NotEmpty(t, logs.FilterMessage("subscription failed").All())
			}
		})
	}
}

// TestCallerInputKeepsParserText: what another library says about the caller's
// own input is served as before.
func TestCallerInputKeepsParserText(t *testing.T) {
	handler, _ := nodeHandler(t, "http://"+refusingAddress(t), false, nodeConfig())
	abi := `"[{\"type\":\"function\",\"name\":\"name\",\"inputs\":[],\"outputs\":[],\"stateMutability\":\"view\"}]"`
	call := func(abi, params string) string {
		return "{ a: contractCall(address: " + nodeAddressArg + `, method: "name", abi: ` + abi + params + ") { rawResult } }"
	}
	for query, want := range map[string]string{
		call(`"not json"`, ""):     "failed to parse provided ABI: invalid character 'o' in literal null (expecting 'u')",
		call(abi, `, params: "{"`): "failed to parse parameters: unexpected end of JSON input",
	} {
		result := handler.Execute(context.Background(), query, nil)
		require.Len(t, result.Errors, 1, query)
		assert.Equal(t, want, result.Errors[0].Message)
	}
}

// TestRefusedErrorsAreLoggedUpToABound: every refused field answers the fixed
// text, and the log does not grow with their number.
func TestRefusedErrorsAreLoggedUpToABound(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	h := &Handler{logger: zap.New(core)}
	errs := make([]error, maxLoggedErrors+5)
	for i := range errs {
		errs[i] = &resolverFailure{err: &port.StoreError{Cause: errors.New("placeholder-cause")}, message: "failed to get logs"}
	}
	errs[len(errs)-1] = &port.StoreError{Cause: errors.New("placeholder-cause")}
	result := h.publicErrors(&graphql.Result{Errors: gqlerrors.FormatErrors(errs...)})
	for _, e := range result.Errors {
		assert.Equal(t, publicerror.Internal, e.Message)
	}
	assert.Equal(t, maxLoggedErrors, logs.FilterMessage("GraphQL request failed").Len())
	rest := logs.FilterMessage("GraphQL request failed in more fields").All()
	require.Len(t, rest, 1)
	assert.EqualValues(t, 5, rest[0].ContextMap()["fields"])
	assert.Equal(t, []interface{}{"failed to get logs"}, rest[0].ContextMap()["failures"], "each message once")
}
