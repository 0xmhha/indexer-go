package graphql

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSubscriptionKind: the kind is a root field of the document, read with
// the parser.
func TestSubscriptionKind(t *testing.T) {
	for _, tt := range []struct{ name, query, want string }{
		{"plain", `subscription { newBlock { number } }`, "newBlock"},
		{"each built-in", `subscription { newPendingTransactions { hash } }`, "newPendingTransactions"},
		{"no operation keyword", `{ newBlock }`, "newBlock"},
		{"another operation type", `query { logs { address } }`, "logs"},
		{"name in a comment", "subscription {\n # \"reorg\" validatorSet\n newBlock { number } }", "newBlock"},
		{"name in a string", `subscription { logs(filter: {address: "reorg"}) { address } }`, "logs"},
		{"name as an alias", `subscription { reorg: newBlock { number } }`, "newBlock"},
		{"name as a nested field", `subscription { newBlock { logs } }`, "newBlock"},
		{"name as the operation's", `subscription reorg { newBlock { number } }`, "newBlock"},
		{"variable arguments", `subscription S($filter: LogFilter!) { logs(filter: $filter) { address } }`, "logs"},
		{"fragment at the root", `subscription { ...F } fragment F on Subscription { reorg { id } }`, "reorg"},
		{"inline fragment", `subscription { ... on Subscription { chainConfig { parameter } } }`, "chainConfig"},
		{"cyclic fragments", `subscription { ...A } fragment A on Subscription { ...B } fragment B on Subscription { ...A logs }`, "logs"},
		{"search order decides", `subscription { logs newBlock reorg }`, "reorg"},
		{"unknown field", `subscription { unknown { field } }`, ""},
		{"longer unknown name", `subscription { newBlocks }`, ""},
		{"a query of another field", `query { block { number } }`, ""},
		{"not GraphQL, served as before", `newBlock`, "newBlock"},
		{"unclosed, served as before", `subscription { newBlock`, "newBlock"},
		{"empty selection", `subscription { newBlock {} }`, "newBlock"},
		{"trailing semicolon", `subscription { logs };`, "logs"},
		{"null literal", `subscription { reorg: logs(filter: null) { address } }`, "logs"},
		{"nulls in a list", `subscription { logs(filter: {topics: [null, null]}) { address } }`, "logs"},
		{"unreadable, name only in a comment", "{ x # newBlock\n", ""},
		{"unreadable, name only in a string", `{ x(a: "newBlock") ;`, ""},
		{"unreadable without a name", `{ x`, ""},
		{"empty", ``, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SubscriptionKind(tt.query))
		})
	}
}

func TestReadPlainSubscription(t *testing.T) {
	const two = `subscription A { newBlock { number } } subscription B { logs { address } }`
	for _, tt := range []struct {
		name, query, operation string
		want                   plainSubscription
	}{
		{"named operation", two, "B", plainSubscription{kind: "logs"}},
		{"no name searches all", two, "", plainSubscription{kind: "newBlock", severalRootFields: true}},
		{"unknown name searches all", two, "C", plainSubscription{kind: "newBlock", severalRootFields: true}},
		{"not a subscription", `{ newBlock }`, "", plainSubscription{kind: "newBlock", notSubscription: true}},
		{"several root fields", `subscription { logs newBlock }`, "", plainSubscription{kind: "newBlock", severalRootFields: true}},
		{"one field twice", `subscription { a: logs b: logs }`, "", plainSubscription{kind: "logs"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			read, err := readPlainSubscription(tt.query, tt.operation)
			require.NoError(t, err)
			assert.Equal(t, tt.want, read)
		})
	}
}

// FuzzReadSubscriptionDocument: no document up to the size of a message
// panics or hangs either reader.
func FuzzReadSubscriptionDocument(f *testing.F) {
	for _, seed := range []string{
		`subscription { newBlock { number } }`,
		`subscription { ...A } fragment A on Subscription { ...A }`,
		`subscription($a: Boolean!) { n: newBlock @include(if: $a) { __typename ...T } } fragment T on Block { ...T }`,
		`subscription { logs(filter: {topics: [["0x"]]}) { address } }`,
		"subscription {\n # \"reorg\"\n newBlock }",
		`{`, `"""`, strings.Repeat("{a", 500),
	} {
		f.Add(seed, "")
	}
	handler := newTestSubscriptionHandler(f)
	f.Fuzz(func(t *testing.T, query, operation string) {
		if len(query)+len(operation) > maxMessageSize {
			t.Skip("over the message size the server reads")
		}
		done := make(chan string, 2)
		go func() {
			_, _ = readPlainSubscription(query, operation)
			done <- "read"
			_, _ = handler.compileSubscription(subscribePayload{Query: query, OperationName: operation})
			done <- "compile"
		}()
		stage := "nothing"
		for range 2 {
			select {
			case stage = <-done:
			case <-time.After(3 * time.Second):
				t.Fatalf("no answer in 3s after %s: %q %q", stage, query, operation)
			}
		}
	})
}
