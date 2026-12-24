package graphql

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// oldSubscriptionKind is the selection the server used before it read
// documents with the parser: a search of the text for the names, the
// registered ones first.
func oldSubscriptionKind(query string) string {
	best := ""
	for _, name := range registeredSubscriptionNames() {
		if len(name) > len(best) && strings.Contains(query, name) {
			best = name
		}
	}
	if best != "" {
		return best
	}
	for _, name := range []string{"newPendingTransactions", "reorg", "validatorSet", "chainConfig", "newBlock", "newTransaction", "logs"} {
		if strings.Contains(query, name) {
			return name
		}
	}
	return ""
}

// TestPlainDocumentsStayAccepted generates documents of one subscription in
// the shapes clients write, well formed and not, and compares the reader with
// the old search: a document it served is still served, by the root field.
func TestPlainDocumentsStayAccepted(t *testing.T) {
	kinds := []string{"newPendingTransactions", "reorg", "validatorSet", "chainConfig", "newBlock", "newTransaction", "logs"}
	heads := []string{"subscription ", "subscription S ", "subscription S($v: LogFilter = null) ", "query ", ""}
	aliases := []string{"", "x: ", "reorg: ", "logs: "}
	arguments := []string{"", "(filter: null)", "(filter: {address: null, topics: [null, \"a\"]})", "(filter: $v)",
		"(filter: {address: \"newBlock reorg\"})", "(limit: 1, filter: [null])", "()", "(filter: {topics: [[null]]})"}
	selections := []string{"", " { number }", " {}", " { a: hash logs }", " { ...F }", " { x(a: null) }"}
	tails := []string{"", ";", " }", " # reorg\n", " fragment F on Block { hash }", " {", ",", " \"", " null"}
	random := rand.New(rand.NewPCG(1, 2))
	pick := func(from []string) string { return from[random.IntN(len(from))] }
	for range 20000 {
		kind := pick(kinds)
		alias := pick(aliases)
		open, closing := "{ ", " }"
		if random.IntN(12) == 0 {
			closing = ""
		}
		if random.IntN(20) == 0 {
			open = ""
		}
		head := pick(heads)
		if open == "" && head != "" {
			continue // the name would be the operation's, not a field's
		}
		query := head + open + alias + kind + pick(arguments) + pick(selections) + closing + pick(tails)
		old := oldSubscriptionKind(query)
		got := SubscriptionKind(query)
		// The root field decides; a document nothing can read keeps the old
		// answer, which an alias could have given.
		if got != kind && got != old {
			assert.Equal(t, kind, got, "old %q: %q", old, query)
			return
		}
		if parsedQuery(query) {
			if !assert.Equal(t, kind, got, "%q", query) {
				return
			}
		}
	}
}

// parsedQuery reports whether the parser reads the document.
func parsedQuery(query string) bool {
	_, err := parsePlain(query)
	return err == nil
}
