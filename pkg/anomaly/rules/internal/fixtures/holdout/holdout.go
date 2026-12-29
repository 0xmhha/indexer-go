// Package holdout has the fixtures that are only reported: no threshold is
// chosen by them. A change made after looking at their results is written down
// with the change.
package holdout

import (
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules/internal/fixtures"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

type block = fixtures.Block

var account = fixtures.Account

// Fixtures returns the set.
func Fixtures() []fixtures.Fixture {
	noisy := []block{{Moves: []int64{200}}, {Moves: []int64{5000}}, {Moves: []int64{800}}, {Moves: []int64{2500}},
		{Moves: []int64{100}}}
	warm := func(after ...block) []block { return append(fixtures.Repeat(80, noisy...), after...) }
	approvals := func() (logs []model.Log) {
		for i := 1; i <= 8; i++ {
			logs = append(logs, fixtures.Approval(account(i), account(0x7e)))
		}
		return logs
	}
	drain := func(n int) []block {
		return fixtures.Repeat(n, block{Want: []string{"transfer-surge"}, Moves: []int64{6000}})
	}
	return []fixtures.Fixture{
		{Name: "noisy token, large transfer", Blocks: warm(block{Want: []string{"transfer-surge"}, Moves: []int64{60_000}})},
		{Name: "noisy token, moderate drain", Blocks: warm(block{Want: []string{"transfer-surge"}, Moves: []int64{9000}})},
		{Name: "drain split over blocks", Blocks: warm(drain(10)...)},
		{Name: "planned treasury move", Blocks: warm(block{Moves: []int64{80_000}})},
		{Name: "shallow reorganization", Blocks: []block{{ReorgDepth: 3, OK: 2}}},
		{Name: "popular mint contest", Blocks: []block{{OK: 2, Failed: 48}}},
		{Name: "spam in a small block", Blocks: []block{{Want: []string{"failed-transactions"}, Failed: 15}}},
		{Name: "one validator of four down", Blocks: fixtures.Repeat(3, block{Validators: 4, Signers: 3})},
		{Name: "new exchange router", Blocks: []block{{Logs: approvals()}}},
		{Name: "planned maintenance", Blocks: []block{{Logs: []model.Log{fixtures.Paused(account(0x20))}}}},
	}
}
