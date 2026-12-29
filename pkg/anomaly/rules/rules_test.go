package rules_test

import (
	"context"
	"encoding/binary"
	"math"
	"math/big"
	"slices"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/anomaly/anomalytest"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var (
	approvalTopic = crypto.Keccak256Hash([]byte("Approval(address,address,uint256)"))
	transferTopic = crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)"))
	pausedTopic   = crypto.Keccak256Hash([]byte("Paused(address)"))
	upgradedTopic = crypto.Keccak256Hash([]byte("Upgraded(address)"))

	maxUint256 = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	unlimited  = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 96), big.NewInt(1))

	blockHash = common.HexToHash("0xb1")
)

func addr(n int) common.Address { return common.BigToAddress(big.NewInt(int64(n))) }

var (
	tokenA, tokenB = addr(0xa0), addr(0xb0)
	spender        = addr(0x5e)
	operator       = addr(0x0b)
	collector      = addr(0xc0) // where swept tokens go, no owner of the tests
)

func topic(a common.Address) common.Hash { return common.BytesToHash(a[:]) }

func word(v *big.Int) []byte { return common.BigToHash(v).Bytes() }

func logOf(contract common.Address, data []byte, topics ...common.Hash) model.Log {
	return model.Log{Address: contract, Topics: topics, Data: data}
}

func approval(token, owner, to common.Address, v *big.Int) model.Log {
	return logOf(token, word(v), approvalTopic, topic(owner), topic(to))
}

func transfer(token, from, to common.Address, v *big.Int) model.Log {
	return logOf(token, word(v), transferTopic, topic(from), topic(to))
}

func paused(contract common.Address) model.Log {
	return logOf(contract, word(big.NewInt(1)), pausedTopic)
}

func upgraded(proxy, implementation common.Address) model.Log {
	return logOf(proxy, nil, upgradedTopic, topic(implementation))
}

type tx struct {
	from     common.Address
	to       *common.Address
	reverted bool
	opaque   bool
	logs     []model.Log
}

func viewOf(t testing.TB, number uint64, txs ...tx) anomaly.BlockAnalysisView {
	t.Helper()
	block := &model.Block{Number: number, Hash: blockHash}
	var receipts []*model.Receipt
	var index uint
	for i, x := range txs {
		hash := common.BigToHash(big.NewInt(int64(i + 1)))
		block.Transactions = append(block.Transactions,
			&model.Transaction{Hash: hash, From: x.from, To: x.to, Value: new(big.Int), Opaque: x.opaque})
		r := &model.Receipt{TxHash: hash, Status: model.ReceiptStatusSuccessful}
		if x.reverted {
			r.Status = model.ReceiptStatusFailed
		}
		for _, l := range x.logs {
			l.Index = index
			index++
			r.Logs = append(r.Logs, &l)
		}
		receipts = append(receipts, r)
	}
	v, err := anomaly.NewBlockAnalysisView(anomaly.BlockInput{ChainID: 1, Block: block, Receipts: receipts})
	require.NoError(t, err)
	return v
}

func analyze(t testing.TB, d anomaly.Detector, txs ...tx) []anomaly.Finding {
	t.Helper()
	r, err := anomaly.NewRegistry(d)
	require.NoError(t, err)
	got, err := r.Analyze(context.Background(), viewOf(t, 7, txs...))
	require.NoError(t, err)
	return got
}

// summary is what the tests compare of a finding.
type summary struct {
	subject  common.Address
	severity anomaly.Severity
	score    string
	logs     []int
	omitted  uint
}

func summaries(t testing.TB, findings []anomaly.Finding) []summary {
	t.Helper()
	out := []summary{}
	for _, f := range findings {
		var logs []int
		for _, e := range f.Evidence() {
			assert.Equal(t, anomaly.EvidenceLog, e.Kind)
			assert.Equal(t, blockHash, e.BlockHash)
			n, err := strconv.Atoi(e.Key)
			require.NoError(t, err)
			logs = append(logs, n)
		}
		slices.Sort(logs)
		out = append(out, summary{common.HexToAddress(f.Subject()), f.Severity(), f.Score().String(), logs,
			f.OmittedEvidence()})
	}
	slices.SortFunc(out, func(a, b summary) int { return a.subject.Cmp(b.subject) })
	return out
}

func span(from, to int) []int {
	var out []int
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

// approvals is one unlimited approval of spender by each of the owners
// 1..n, a transaction each.
func approvals(n int) []tx {
	var out []tx
	for i := 1; i <= n; i++ {
		out = append(out, tx{from: addr(i), to: &tokenA, logs: []model.Log{approval(tokenA, addr(i), spender, maxUint256)}})
	}
	return out
}

func sweepBy(from common.Address, to *common.Address, reverted bool, owners ...int) tx {
	x := tx{from: from, to: to, reverted: reverted}
	for _, o := range owners {
		x.logs = append(x.logs, transfer(tokenA, addr(o), collector, big.NewInt(10)))
	}
	return x
}

func sweepDetector(t testing.TB, change func(*rules.ApprovalSweepSettings)) *rules.ApprovalSweep {
	t.Helper()
	s := rules.DefaultApprovalSweepSettings()
	if change != nil {
		change(&s)
	}
	d, err := rules.NewApprovalSweep(s)
	require.NoError(t, err)
	return d
}

func TestApprovalSweep(t *testing.T) {
	found := func(sev anomaly.Severity, score string, logs ...int) []summary {
		return []summary{{spender, sev, score, logs, 0}}
	}
	one := func(l model.Log) []tx { return append(approvals(4), tx{from: addr(5), logs: []model.Log{l}}) }
	good := approval(tokenA, addr(5), spender, unlimited)
	edited := func(change func(*model.Log)) model.Log {
		l := good
		l.Topics, l.Data = slices.Clone(l.Topics), slices.Clone(l.Data)
		change(&l)
		return l
	}
	reverted := approvals(5)
	reverted[4].reverted = true
	contract := addr(0x99)

	tests := []struct {
		name     string
		settings func(*rules.ApprovalSweepSettings)
		txs      []tx
		want     []summary
	}{
		{name: "one owner below the threshold", txs: approvals(4)},
		{name: "at the threshold", txs: approvals(5), want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "one owner above", txs: approvals(6), want: found(anomaly.SeverityMedium, "1.200000", span(0, 6)...)},
		{name: "allowance at the threshold", txs: one(good), want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "allowance one below", txs: one(approval(tokenA, addr(5), spender, new(big.Int).Sub(unlimited, big.NewInt(1))))},
		{name: "allowance one above", txs: one(approval(tokenA, addr(5), spender, new(big.Int).Add(unlimited, big.NewInt(1)))),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "ordinary allowance", txs: one(approval(tokenA, addr(5), spender, big.NewInt(1000)))},
		{name: "owners over two tokens", txs: one(approval(tokenB, addr(5), spender, maxUint256)),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "one owner again is one owner", txs: one(approval(tokenB, addr(1), spender, maxUint256))},
		{name: "duplicates within a transaction", txs: []tx{{logs: []model.Log{good, good, good, good, good}}}},
		{name: "another spender", txs: one(approval(tokenA, addr(5), operator, maxUint256))},
		{name: "ERC-721 approval", txs: one(edited(func(l *model.Log) { l.Topics, l.Data = append(l.Topics, topic(addr(1))), nil }))},
		{name: "ERC-721 topic count with data", txs: one(edited(func(l *model.Log) { l.Topics = append(l.Topics, common.Hash{}) }))},
		{name: "two topics", txs: one(edited(func(l *model.Log) { l.Topics = l.Topics[:2] }))},
		{name: "no topics", txs: one(edited(func(l *model.Log) { l.Topics = nil }))},
		{name: "truncated data", txs: one(edited(func(l *model.Log) { l.Data = l.Data[:31] }))},
		{name: "long data", txs: one(edited(func(l *model.Log) { l.Data = append(l.Data, 0) }))},
		{name: "unknown topic", txs: one(edited(func(l *model.Log) { l.Topics[0] = common.HexToHash("0x1") }))},
		{name: "owner not an address", txs: one(edited(func(l *model.Log) { l.Topics[1][0] = 1 }))},
		{name: "spender not an address", txs: one(edited(func(l *model.Log) { l.Topics[2][0] = 1 }))},
		{name: "zero spender", txs: func() []tx {
			var out []tx
			for i := 1; i <= 5; i++ {
				out = append(out, tx{logs: []model.Log{approval(tokenA, addr(i), common.Address{}, maxUint256)}})
			}
			return out
		}()},
		{name: "reverted approval", txs: reverted},
		{name: "trusted spender",
			settings: func(s *rules.ApprovalSweepSettings) { s.TrustedSpenders = []common.Address{spender} }, txs: approvals(5)},

		{name: "one owner drained stays medium", txs: append(approvals(5), sweepBy(operator, &spender, false, 1)),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 6)...)},
		{name: "swept through the spender contract", txs: append(approvals(5), sweepBy(operator, &spender, false, 1, 2)),
			want: found(anomaly.SeverityHigh, "1.000000", span(0, 7)...)},
		{name: "swept by the spender account", txs: append(approvals(5), sweepBy(spender, &tokenA, false, 1, 2)),
			want: found(anomaly.SeverityHigh, "1.000000", span(0, 7)...)},
		{name: "one owner drained twice", txs: append(approvals(5), sweepBy(operator, &spender, false, 1, 1)),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 7)...)},
		{name: "owners send their own swaps",
			txs:  append(approvals(5), sweepBy(addr(1), &spender, false, 1), sweepBy(addr(2), &spender, false, 2)),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "transfers unrelated to the spender", txs: append(approvals(5), sweepBy(operator, &contract, false, 1, 2)),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "transfers before the approvals", txs: append([]tx{sweepBy(operator, &spender, false, 1, 2)}, approvals(5)...),
			want: found(anomaly.SeverityMedium, "1.000000", span(2, 7)...)},
		{name: "reverted sweep", txs: append(approvals(5), sweepBy(operator, &spender, true, 1, 2)),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "transfer of a token not approved", txs: append(approvals(5), tx{from: operator, to: &spender, logs: []model.Log{
			transfer(tokenB, addr(1), operator, big.NewInt(1)), transfer(tokenB, addr(2), operator, big.NewInt(1))}}),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "ERC-721 transfers", txs: append(approvals(5), tx{from: operator, to: &spender, logs: []model.Log{
			logOf(tokenA, nil, transferTopic, topic(addr(1)), topic(operator), common.Hash{}),
			logOf(tokenA, nil, transferTopic, topic(addr(2)), topic(operator), common.Hash{})}}),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "evidence is limited", txs: approvals(rules.MaxEvidence + 3),
			want: []summary{{spender, anomaly.SeverityMedium, "7.000000", span(0, rules.MaxEvidence), 3}}},
		{name: "the limit keeps sweeping transfers", txs: append(approvals(40), sweepBy(operator, &spender, false, 1, 2)),
			want: []summary{{spender, anomaly.SeverityHigh, "8.000000", append(span(0, 30), 40, 41), 10}}},
		{name: "many sweeping transfers leave half to approvals", txs: append(approvals(40),
			sweepBy(addr(0x7777), &spender, false, span(1, 41)...)),
			want: []summary{{spender, anomaly.SeverityHigh, "8.000000", append(span(0, 16), span(40, 56)...), 48}}},
		{name: "transfers of nothing sweep nothing", txs: append(approvals(5), tx{from: operator, to: &spender, logs: []model.Log{
			transfer(tokenA, addr(1), operator, new(big.Int)), transfer(tokenA, addr(2), operator, new(big.Int))}}),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "transfers to the owner sweep nothing", txs: append(approvals(5), tx{from: operator, to: &spender, logs: []model.Log{
			transfer(tokenA, addr(1), addr(1), big.NewInt(1)), transfer(tokenA, addr(2), addr(2), big.NewInt(1))}}),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "the spender is not an owner", txs: one(approval(tokenA, spender, spender, maxUint256))},
		{name: "the zero address is not an owner", txs: one(approval(tokenA, common.Address{}, spender, maxUint256))},
		{name: "an owner approving twice", txs: append(approvals(5), approvals(1)...),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "few approvals leave more than half to transfers",
			txs:  append(approvals(5), sweepBy(operator, &spender, false, slices.Repeat([]int{1, 2, 3, 4, 5}, 8)...)),
			want: []summary{{spender, anomaly.SeverityHigh, "1.000000", span(0, 32), 13}}},
		{name: "spender both sender and target",
			txs:  append(approvals(5), sweepBy(spender, &spender, false, slices.Repeat([]int{1, 2, 3, 4, 5}, 8)...)),
			want: []summary{{spender, anomaly.SeverityHigh, "1.000000", span(0, 32), 13}}},
		{name: "each swept owner before repeats",
			txs: append(approvals(5), sweepBy(operator, &spender, false,
				append(slices.Repeat([]int{1}, 40), 2, 3)...)),
			want: []summary{{spender, anomaly.SeverityHigh, "1.000000", append(span(0, 30), 45, 46), 15}}},
		{name: "an opaque transaction without a sender sweeps nothing",
			txs:  append(approvals(5), tx{opaque: true, to: &spender, logs: sweepBy(operator, nil, false, 1, 2).logs}),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "an opaque transaction with the node's sender",
			txs:  append(approvals(5), tx{opaque: true, from: operator, to: &spender, logs: sweepBy(operator, nil, false, 1, 2).logs}),
			want: found(anomaly.SeverityHigh, "1.000000", span(0, 7)...)},
		{name: "a contract creation sent by the spender", txs: append(approvals(5), sweepBy(spender, nil, false, 1, 2)),
			want: found(anomaly.SeverityHigh, "1.000000", span(0, 7)...)},
		{name: "a contract creation does not name its contract", txs: append(approvals(5), sweepBy(operator, nil, false, 1, 2)),
			want: found(anomaly.SeverityMedium, "1.000000", span(0, 5)...)},
		{name: "two spenders", settings: func(s *rules.ApprovalSweepSettings) { s.MinOwners = 2 },
			txs: []tx{{logs: []model.Log{
				approval(tokenA, addr(1), spender, maxUint256), approval(tokenA, addr(2), spender, maxUint256),
				approval(tokenA, addr(1), operator, maxUint256), approval(tokenA, addr(2), operator, maxUint256)}}},
			want: []summary{{operator, anomaly.SeverityMedium, "1.000000", []int{2, 3}, 0},
				{spender, anomaly.SeverityMedium, "1.000000", []int{0, 1}, 0}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summaries(t, analyze(t, sweepDetector(t, tt.settings), tt.txs...))
			assert.Equal(t, append([]summary{}, tt.want...), got)
		})
	}
}

func TestEmergencyPause(t *testing.T) {
	system, other := addr(0x100), addr(0x101)
	custom := crypto.Keccak256Hash([]byte("EmergencyPaused(uint256)"))
	customSettings := rules.EmergencyPauseSettings{
		Events:    []rules.EventShape{{Topic: custom, Topics: 2}},
		Contracts: []common.Address{system},
	}
	proposal := logOf(system, nil, custom, common.HexToHash("0x3"))
	indexed := logOf(other, nil, pausedTopic, topic(operator))
	one := func(l model.Log) []tx { return []tx{{logs: []model.Log{l}}} }
	medium := func(a common.Address, logs ...int) []summary {
		return []summary{{a, anomaly.SeverityMedium, "1.000000", logs, 0}}
	}

	tests := []struct {
		name     string
		settings *rules.EmergencyPauseSettings // nil means the defaults
		txs      []tx
		want     []summary
	}{
		{name: "Paused of any contract", txs: one(paused(other)), want: medium(other, 0)},
		{name: "Paused with an indexed account", txs: one(indexed), want: medium(other, 0)},
		{name: "Unpaused", txs: one(logOf(other, word(big.NewInt(1)), crypto.Keccak256Hash([]byte("Unpaused(address)"))))},
		{name: "unknown topic", txs: one(proposal)},
		{name: "truncated data", txs: one(logOf(other, make([]byte, 31), pausedTopic))},
		{name: "no data and no account", txs: one(logOf(other, nil, pausedTopic))},
		{name: "extra topic", txs: one(logOf(other, word(big.NewInt(1)), pausedTopic, common.Hash{}))},
		{name: "no topics", txs: one(logOf(other, nil))},
		{name: "reverted", txs: []tx{{reverted: true, logs: []model.Log{paused(other)}}}},
		{name: "one finding per contract", txs: []tx{{logs: []model.Log{paused(other), paused(system), paused(other)}}},
			want: []summary{{system, anomaly.SeverityMedium, "1.000000", []int{1}, 0},
				{other, anomaly.SeverityMedium, "1.000000", []int{0, 2}, 0}}},
		{name: "evidence is limited", txs: []tx{{logs: slices.Repeat([]model.Log{paused(other)}, rules.MaxEvidence+5)}},
			want: []summary{{other, anomaly.SeverityMedium, "1.000000", span(0, rules.MaxEvidence), 5}}},
		{name: "watched contract and event", settings: &customSettings, txs: one(proposal),
			want: []summary{{system, anomaly.SeverityHigh, "1.000000", []int{0}, 0}}},
		{name: "another contract is not watched", settings: &customSettings,
			txs: one(logOf(other, nil, custom, common.HexToHash("0x3")))},
		{name: "an event of four topics",
			settings: &rules.EmergencyPauseSettings{Events: []rules.EventShape{{Topic: custom, Topics: 4}}},
			txs:      one(logOf(other, nil, custom, common.Hash{}, common.Hash{}, common.Hash{})), want: medium(other, 0)},
		{name: "another event is not watched", settings: &customSettings, txs: one(paused(system))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := rules.DefaultEmergencyPauseSettings()
			if tt.settings != nil {
				s = *tt.settings
			}
			d, err := rules.NewEmergencyPause(s)
			require.NoError(t, err)
			assert.Equal(t, append([]summary{}, tt.want...), summaries(t, analyze(t, d, tt.txs...)))
		})
	}
}

func mintSettings() rules.LargeMintSettings {
	return rules.LargeMintSettings{Thresholds: map[common.Address]*big.Int{tokenA: big.NewInt(1000)}}
}

func mint(token common.Address, v int64) model.Log {
	return transfer(token, common.Address{}, operator, big.NewInt(v))
}

func TestLargeMint(t *testing.T) {
	high := func(a common.Address, score string, logs ...int) []summary {
		return []summary{{a, anomaly.SeverityHigh, score, logs, 0}}
	}
	one := func(logs ...model.Log) []tx { return []tx{{logs: logs}} }
	huge := transfer(tokenA, common.Address{}, operator, maxUint256)
	anyToken := rules.LargeMintSettings{AnyToken: big.NewInt(500)}
	both := mintSettings()
	both.AnyToken = big.NewInt(5000)

	tests := []struct {
		name     string
		settings *rules.LargeMintSettings
		txs      []tx
		want     []summary
	}{
		{name: "one below", txs: one(mint(tokenA, 999))},
		{name: "at the threshold", txs: one(mint(tokenA, 1000)), want: high(tokenA, "1.000000", 0)},
		{name: "one above", txs: one(mint(tokenA, 1001)), want: high(tokenA, "1.001000", 0)},
		{name: "split over transactions", txs: []tx{{logs: []model.Log{mint(tokenA, 500)}}, {logs: []model.Log{mint(tokenA, 500)}}},
			want: high(tokenA, "1.000000", 0, 1)},
		{name: "sum past 256 bits", txs: one(huge, huge), want: high(tokenA, "9223372036854.775807", 0, 1)},
		{name: "not from zero", txs: one(transfer(tokenA, addr(1), operator, big.NewInt(5000)))},
		{name: "burn", txs: one(transfer(tokenA, operator, common.Address{}, big.NewInt(5000)))},
		{name: "token without a threshold", txs: one(mint(tokenB, math.MaxInt64))},
		{name: "ERC-721 mint", txs: one(logOf(tokenA, nil, transferTopic, common.Hash{}, topic(operator), common.HexToHash("0xffff")))},
		{name: "truncated data", txs: one(logOf(tokenA, make([]byte, 31), transferTopic, common.Hash{}, topic(operator)))},
		{name: "two topics", txs: one(logOf(tokenA, word(big.NewInt(5000)), transferTopic, common.Hash{}))},
		{name: "recipient not an address", txs: one(logOf(tokenA, word(big.NewInt(5000)), transferTopic, common.Hash{}, common.HexToHash("0x01"+"00000000000000000000000000000000000000000000000000000000000000")))},
		{name: "unknown topic", txs: one(logOf(tokenA, word(big.NewInt(5000)), common.HexToHash("0x1"), common.Hash{}, topic(operator)))},
		{name: "reverted", txs: []tx{{reverted: true, logs: []model.Log{mint(tokenA, 5000)}}}},
		{name: "evidence is limited", txs: one(slices.Repeat([]model.Log{mint(tokenA, 100)}, rules.MaxEvidence+2)...),
			want: []summary{{tokenA, anomaly.SeverityHigh, "3.400000", span(0, rules.MaxEvidence), 2}}},
		{name: "any token", settings: &anyToken, txs: one(mint(tokenB, 500), mint(tokenA, 499)),
			want: high(tokenB, "1.000000", 0)},
		{name: "own threshold before the one for any token", settings: &both, txs: one(mint(tokenA, 1000), mint(tokenB, 4999)),
			want: high(tokenA, "1.000000", 0)},
		{name: "a zero mint beside a large one", txs: one(mint(tokenA, 0), mint(tokenA, 1000)), want: high(tokenA, "1.000000", 1)},
		{name: "the largest mints are kept", txs: one(append(slices.Repeat([]model.Log{mint(tokenA, 1)}, rules.MaxEvidence),
			mint(tokenA, 5000), mint(tokenA, 2))...),
			want: []summary{{tokenA, anomaly.SeverityHigh, "5.034000", append(span(0, 30), 32, 33), 2}}},
		{name: "two tokens", settings: &anyToken, txs: one(mint(tokenB, 500), mint(tokenA, 1000)),
			want: []summary{{tokenA, anomaly.SeverityHigh, "2.000000", []int{1}, 0},
				{tokenB, anomaly.SeverityHigh, "1.000000", []int{0}, 0}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := mintSettings()
			if tt.settings != nil {
				s = *tt.settings
			}
			d, err := rules.NewLargeMint(s)
			require.NoError(t, err)
			assert.Equal(t, append([]summary{}, tt.want...), summaries(t, analyze(t, d, tt.txs...)))
		})
	}
}

func TestProxyUpgrade(t *testing.T) {
	proxy, other, impl := addr(0x100), addr(0x101), addr(0x200)
	one := func(logs ...model.Log) []tx { return []tx{{logs: logs}} }
	notAddress := upgraded(proxy, impl)
	notAddress.Topics = []common.Hash{upgradedTopic, common.HexToHash("0xff" + "00000000000000000000000000000000000000000000000000000000000000")}

	tests := []struct {
		name    string
		watched []common.Address
		txs     []tx
		want    []summary
	}{
		{name: "upgrade", txs: one(upgraded(proxy, impl)),
			want: []summary{{proxy, anomaly.SeverityMedium, "1.000000", []int{0}, 0}}},
		{name: "twice in one transaction", txs: one(upgraded(proxy, impl), upgraded(proxy, other)),
			want: []summary{{proxy, anomaly.SeverityMedium, "1.000000", []int{0, 1}, 0}}},
		{name: "the last upgrade is kept", txs: one(slices.Repeat([]model.Log{upgraded(proxy, impl)}, rules.MaxEvidence+4)...),
			want: []summary{{proxy, anomaly.SeverityMedium, "1.000000", append(span(0, 31), 35), 4}}},
		{name: "two proxies", txs: one(upgraded(other, impl), upgraded(proxy, impl)),
			want: []summary{{proxy, anomaly.SeverityMedium, "1.000000", []int{1}, 0},
				{other, anomaly.SeverityMedium, "1.000000", []int{0}, 0}}},
		{name: "watched", watched: []common.Address{proxy}, txs: one(upgraded(proxy, impl), upgraded(other, impl)),
			want: []summary{{proxy, anomaly.SeverityHigh, "1.000000", []int{0}, 0}}},
		{name: "implementation not indexed", txs: one(logOf(proxy, word(big.NewInt(1)), upgradedTopic))},
		{name: "data", txs: one(logOf(proxy, []byte{1}, upgradedTopic, topic(impl)))},
		{name: "extra topic", txs: one(logOf(proxy, nil, upgradedTopic, topic(impl), common.Hash{}))},
		{name: "implementation not an address", txs: one(notAddress)},
		{name: "unknown topic", txs: one(logOf(proxy, nil, common.HexToHash("0x1"), topic(impl)))},
		{name: "reverted", txs: []tx{{reverted: true, logs: []model.Log{upgraded(proxy, impl)}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := rules.NewProxyUpgrade(rules.ProxyUpgradeSettings{Contracts: tt.watched})
			require.NoError(t, err)
			assert.Equal(t, append([]summary{}, tt.want...), summaries(t, analyze(t, d, tt.txs...)))
		})
	}
}

func TestSettingsRefusals(t *testing.T) {
	sweep := func(change func(*rules.ApprovalSweepSettings)) func() error {
		return func() error {
			s := rules.DefaultApprovalSweepSettings()
			change(&s)
			_, err := rules.NewApprovalSweep(s)
			return err
		}
	}
	pause := func(s rules.EmergencyPauseSettings) func() error {
		return func() error { _, err := rules.NewEmergencyPause(s); return err }
	}
	events := func(e ...rules.EventShape) func() error { return pause(rules.EmergencyPauseSettings{Events: e}) }
	large := func(s rules.LargeMintSettings) func() error {
		return func() error { _, err := rules.NewLargeMint(s); return err }
	}
	shape := rules.EventShape{Topic: pausedTopic, Topics: 1, DataBytes: 32}
	zero := []common.Address{{}}
	tooBig := new(big.Int).Add(maxUint256, big.NewInt(1))

	tests := map[string]func() error{
		"one owner is not several":        sweep(func(s *rules.ApprovalSweepSettings) { s.MinOwners, s.MinSweptOwners = 1, 1 }),
		"no swept owners":                 sweep(func(s *rules.ApprovalSweepSettings) { s.MinSweptOwners = 0 }),
		"more swept than owners":          sweep(func(s *rules.ApprovalSweepSettings) { s.MinSweptOwners = s.MinOwners + 1 }),
		"no allowance":                    sweep(func(s *rules.ApprovalSweepSettings) { s.MinAllowance = nil }),
		"zero allowance":                  sweep(func(s *rules.ApprovalSweepSettings) { s.MinAllowance = new(big.Int) }),
		"allowance past 256 bits":         sweep(func(s *rules.ApprovalSweepSettings) { s.MinAllowance = tooBig }),
		"zero trusted spender":            sweep(func(s *rules.ApprovalSweepSettings) { s.TrustedSpenders = zero }),
		"no events":                       events(),
		"no topic":                        events(rules.EventShape{Topics: 1}),
		"no topic count":                  events(rules.EventShape{Topic: pausedTopic}),
		"five topics":                     events(rules.EventShape{Topic: pausedTopic, Topics: 5}),
		"negative data":                   events(rules.EventShape{Topic: pausedTopic, Topics: 1, DataBytes: -32}),
		"data not in words":               events(rules.EventShape{Topic: pausedTopic, Topics: 1, DataBytes: 31}),
		"event twice":                     events(shape, shape),
		"zero pause contract":             pause(rules.EmergencyPauseSettings{Events: []rules.EventShape{shape}, Contracts: zero}),
		"mint defaults have no threshold": large(rules.DefaultLargeMintSettings()),
		"zero threshold":                  large(rules.LargeMintSettings{Thresholds: map[common.Address]*big.Int{tokenA: new(big.Int)}}),
		"missing threshold":               large(rules.LargeMintSettings{Thresholds: map[common.Address]*big.Int{tokenA: nil}}),
		"zero token":                      large(rules.LargeMintSettings{Thresholds: map[common.Address]*big.Int{{}: big.NewInt(1)}}),
		"negative threshold for any":      large(rules.LargeMintSettings{AnyToken: big.NewInt(-1)}),
		"zero threshold for any":          large(rules.LargeMintSettings{AnyToken: new(big.Int)}),
		"zero proxy": func() error {
			_, err := rules.NewProxyUpgrade(rules.ProxyUpgradeSettings{Contracts: zero})
			return err
		},
	}
	for name, build := range tests {
		t.Run(name, func(t *testing.T) { require.ErrorIs(t, build(), rules.ErrSettings) })
	}
}

// Changing the settings after a detector was built changes nothing.
func TestSettingsAreCopied(t *testing.T) {
	s := mintSettings()
	mints, err := rules.NewLargeMint(s)
	require.NoError(t, err)
	s.Thresholds[tokenA].SetInt64(1)
	delete(s.Thresholds, tokenA)
	assert.Empty(t, analyze(t, mints, tx{logs: []model.Log{mint(tokenA, 999)}}))
	assert.Len(t, analyze(t, mints, tx{logs: []model.Log{mint(tokenA, 1000)}}), 1)

	a := rules.DefaultApprovalSweepSettings()
	sweep, err := rules.NewApprovalSweep(a)
	require.NoError(t, err)
	a.MinAllowance.SetInt64(1)
	low := []model.Log{}
	for i := 1; i <= 5; i++ {
		low = append(low, approval(tokenA, addr(i), spender, big.NewInt(100)))
	}
	assert.Empty(t, analyze(t, sweep, tx{logs: low}))
	assert.Equal(t, unlimited, rules.DefaultApprovalSweepSettings().MinAllowance)
}

func allDetectors(t testing.TB) []anomaly.Detector {
	t.Helper()
	pause, err := rules.NewEmergencyPause(rules.DefaultEmergencyPauseSettings())
	require.NoError(t, err)
	mints, err := rules.NewLargeMint(mintSettings())
	require.NoError(t, err)
	upgrades, err := rules.NewProxyUpgrade(rules.ProxyUpgradeSettings{})
	require.NoError(t, err)
	return []anomaly.Detector{sweepDetector(t, nil), pause, mints, upgrades}
}

// Several findings of every detector, so that an order taken from a map shows.
func TestDeterministic(t *testing.T) {
	var logs []model.Log
	for s := range 8 {
		for o := 1; o <= 5; o++ {
			logs = append(logs, approval(tokenA, addr(o), addr(0x1000+s), maxUint256))
		}
		logs = append(logs, paused(addr(0x2000+s)), upgraded(addr(0x3000+s), tokenB))
	}
	logs = append(logs, mint(tokenA, 1000))
	anomalytest.RequireDeterministic(t, anomalytest.Check{
		Detectors: func() []anomaly.Detector { return allDetectors(t) },
		Blocks:    []anomaly.BlockAnalysisView{viewOf(t, 7, tx{logs: logs}), viewOf(t, 8, tx{logs: logs})},
	})
}

// The id of a finding does not depend on how many logs support it.
func TestFindingIDIsStable(t *testing.T) {
	d, err := rules.NewProxyUpgrade(rules.ProxyUpgradeSettings{})
	require.NoError(t, err)
	a := analyze(t, d, tx{logs: []model.Log{upgraded(spender, tokenA)}})
	b := analyze(t, d, tx{logs: []model.Log{upgraded(spender, tokenA), upgraded(spender, tokenB)}})
	require.Len(t, a, 1)
	require.Len(t, b, 1)
	assert.Equal(t, a[0].ID(), b[0].ID())
	assert.Equal(t, "proxy-upgrade", a[0].RuleKey())
	assert.Equal(t, "1", a[0].DetectorVersion())
}

func TestManyLogs(t *testing.T) {
	const n = 100_000
	logs := make([]model.Log, 0, n)
	for i := range n / 4 {
		logs = append(logs, approval(tokenA, addr(0x10000+i), spender, maxUint256), mint(tokenA, 1),
			paused(tokenB), upgraded(tokenB, tokenA))
	}
	view := viewOf(t, 7, tx{logs: logs})
	r, err := anomaly.NewRegistry(allDetectors(t)...)
	require.NoError(t, err)
	got, err := r.Analyze(context.Background(), view)
	require.NoError(t, err)
	require.Len(t, got, 4)
	for _, f := range got {
		assert.Len(t, f.Evidence(), rules.MaxEvidence, f.DetectorID())
		assert.Equal(t, uint(n/4-rules.MaxEvidence), f.OmittedEvidence(), f.DetectorID())
	}
}

func TestCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	view := viewOf(t, 7, tx{logs: []model.Log{paused(tokenA)}})
	for _, d := range allDetectors(t) {
		_, err := d.AnalyzeBlock(ctx, view)
		assert.ErrorIs(t, err, context.Canceled, d.ID())
	}
}

// fuzzLogs reads logs from arbitrary bytes. Known topics and small addresses
// are frequent, so that the rules are reached.
func fuzzLogs(in []byte) []model.Log {
	known := []common.Hash{approvalTopic, transferTopic, pausedTopic, upgradedTopic, {}, topic(tokenA), topic(spender),
		topic(addr(1)), topic(addr(2)), topic(addr(3)), topic(addr(4)), topic(addr(5))}
	next := func(n int) []byte {
		out := make([]byte, n)
		in = in[copy(out, in):]
		return out
	}
	var logs []model.Log
	for len(in) > 0 && len(logs) < 256 {
		l := model.Log{Address: []common.Address{tokenA, tokenB, {}}[int(next(1)[0])%3]}
		for range int(next(1)[0]) % 6 {
			if i := int(next(1)[0]); i < len(known) {
				l.Topics = append(l.Topics, known[i])
			} else {
				l.Topics = append(l.Topics, common.BytesToHash(next(32)))
			}
		}
		switch size := int(next(1)[0]); size {
		case 0:
		case 1:
			l.Data = maxUint256.FillBytes(make([]byte, 32))
		default:
			l.Data = next(size % 70)
		}
		logs = append(logs, l)
	}
	return logs
}

func FuzzLogs(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 3, 0, 7, 6, 1}) // an unlimited approval
	f.Add([]byte{0, 3, 1, 4, 7, 1}) // a mint
	f.Add([]byte{0, 1, 2, 32})      // Paused
	f.Add([]byte{0, 2, 3, 5, 0})    // Upgraded
	f.Add([]byte{0, 4, 1, 4, 7, 5, 0})
	f.Add([]byte{0, 2, 0, 200})
	sweep := []byte{}
	for owner := byte(7); owner < 12; owner++ {
		sweep = append(sweep, 0, 3, 0, owner, 6, 1)
	}
	sweep = append(sweep, 0, 3, 1, 7, 8, 1, 0, 3, 1, 8, 7, 1)
	f.Add(sweep)
	f.Add(binary.BigEndian.AppendUint64(nil, math.MaxUint64))
	f.Fuzz(func(t *testing.T, in []byte) {
		view := viewOf(t, 7, tx{from: spender, to: &tokenA, logs: fuzzLogs(in)})
		var first []anomaly.Finding
		for i := range 2 {
			r, err := anomaly.NewRegistry(allDetectors(t)...)
			require.NoError(t, err)
			got, err := r.Analyze(context.Background(), view)
			require.NoError(t, err)
			for _, f := range got {
				require.LessOrEqual(t, len(f.Evidence()), rules.MaxEvidence)
				require.NotEmpty(t, f.Evidence())
			}
			if i == 0 {
				first = got
				continue
			}
			require.Equal(t, first, got)
		}
	})
}

func TestLargestAllowanceIsAccepted(t *testing.T) {
	sweepDetector(t, func(s *rules.ApprovalSweepSettings) { s.MinAllowance = maxUint256 })
}

func TestEventsAndAnyTokenAreCopied(t *testing.T) {
	p := rules.DefaultEmergencyPauseSettings()
	pause, err := rules.NewEmergencyPause(p)
	require.NoError(t, err)
	clear(p.Events)
	assert.Len(t, analyze(t, pause, tx{logs: []model.Log{paused(tokenA)}}), 1)

	m := rules.LargeMintSettings{AnyToken: big.NewInt(1000)}
	mints, err := rules.NewLargeMint(m)
	require.NoError(t, err)
	m.AnyToken.SetInt64(1)
	assert.Empty(t, analyze(t, mints, tx{logs: []model.Log{mint(tokenB, 999)}}))
}

// The registry sorts by ID, so the order of a detector is read from it.
func TestFindingsInAddressOrder(t *testing.T) {
	d, err := rules.NewProxyUpgrade(rules.ProxyUpgradeSettings{})
	require.NoError(t, err)
	var logs []model.Log
	var want []string
	for i := range 32 {
		logs = append(logs, upgraded(addr(0x100+31-i), tokenA))
		want = append(want, anomaly.AddressSubject(addr(0x100+i)).String())
	}
	found, err := d.AnalyzeBlock(context.Background(), viewOf(t, 7, tx{logs: logs}))
	require.NoError(t, err)
	var got []string
	for _, f := range found {
		got = append(got, f.Subject())
	}
	assert.Equal(t, want, got)
}

// cancelledLater is not cancelled at its first check and is from then on.
type cancelledLater struct {
	context.Context
	checks *int
}

func (c cancelledLater) Err() error {
	*c.checks++
	if *c.checks > 1 {
		return context.Canceled
	}
	return nil
}

func TestCancelledInTheBlock(t *testing.T) {
	x := tx{logs: []model.Log{paused(tokenA)}}
	view := viewOf(t, 7, x, x, x)
	for _, d := range allDetectors(t) {
		found, err := d.AnalyzeBlock(cancelledLater{context.Background(), new(int)}, view)
		assert.ErrorIs(t, err, context.Canceled, d.ID())
		assert.Empty(t, found, d.ID())
	}
}
