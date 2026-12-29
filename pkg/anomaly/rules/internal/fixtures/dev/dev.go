// Package dev has the fixtures on which thresholds may be adjusted.
package dev

import (
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules/internal/fixtures"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

type block = fixtures.Block

var account = fixtures.Account

// sweep has five owners approve one spender, which takes from two of them.
func sweep() []model.Log {
	var logs []model.Log
	for i := 1; i <= 5; i++ {
		logs = append(logs, fixtures.Approval(account(i), account(0x5e)))
	}
	return logs
}

// Fixtures returns the set.
func Fixtures() []fixtures.Fixture {
	quiet := []block{{Moves: []int64{1000}, OK: 30}, {Moves: []int64{1100}, OK: 25, Failed: 2},
		{Moves: []int64{900, 150}, OK: 40}, {OK: 5}}
	warm := func(after ...block) []block { return append(fixtures.Repeat(60, quiet...), after...) }
	return []fixtures.Fixture{
		{Name: "quiet traffic", Blocks: warm()},
		{Name: "reorganization of 4 blocks and spam", Blocks: []block{
			{Want: []string{"deep-reorg"}, ReorgDepth: 4, OK: 3},
			{ReorgDepth: 1, OK: 3},
			{Want: []string{"failed-transactions"}, OK: 5, Failed: 95},
		}},
		{Name: "validators drop out", Blocks: []block{
			{Validators: 7, Signers: 7},
			{Want: []string{"round-change"}, Validators: 7, Signers: 6, Round: 3},
			{Want: []string{"low-participation"}, Validators: 7, Signers: 4},
			{Validators: 7, Signers: 5, Round: 1},
		}},
		{Name: "one large transfer", Blocks: warm(
			block{Want: []string{"transfer-surge"}, Moves: []int64{50_000}}, block{Moves: []int64{1000}})},
		{Name: "approval sweep", Blocks: []block{{Want: []string{"approval-sweep"}, Logs: append(sweep(),
			fixtures.Transfer(account(1), account(0x5e), 10), fixtures.Transfer(account(2), account(0x5e), 10))}}},
		{Name: "pause, mint and upgrade", Blocks: []block{
			{Want: []string{"emergency-pause"}, Logs: []model.Log{fixtures.Paused(account(0x10))}},
			{Want: []string{"large-mint"}, Logs: []model.Log{fixtures.Transfer(account(0), account(3), 2_000_000)}},
			{Want: []string{"proxy-upgrade"}, Logs: []model.Log{fixtures.Upgraded(account(0x10), account(0x11))}},
		}},
	}
}
