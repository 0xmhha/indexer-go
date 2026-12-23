package systemcontracts

import (
	"context"
	"math"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// TestDynamicFieldsMustFit: a dynamic field of an event is read only when its
// offset and length words fit in the log data; otherwise the event is indexed
// without it.
func TestDynamicFieldsMustFit(t *testing.T) {
	word := func(v *big.Int) []byte { return common.LeftPadBytes(v.Bytes(), 32) }
	num := func(v uint64) *big.Int { return new(big.Int).SetUint64(v) }
	beyond := func(low int64) *big.Int {
		return new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(low))
	}

	// Each event has its dynamic field's offset at word offsetAt and its
	// length word after head words.
	events := map[string]struct {
		head, offsetAt, topics int
		parse                  func(*SystemContractEventParser, *model.Log) error
		field                  func(*mockSystemContractWriter) string
	}{
		"ProposalCreated": {4, 3, 3,
			func(p *SystemContractEventParser, l *model.Log) error {
				return p.parseProposalCreatedEvent(context.Background(), l)
			},
			func(m *mockSystemContractWriter) string { return string(m.proposals[0].CallData) }},
		"DepositMintProposed": {3, 2, 4,
			func(p *SystemContractEventParser, l *model.Log) error {
				return p.parseDepositMintProposedEvent(context.Background(), l)
			},
			func(m *mockSystemContractWriter) string { return m.depositMintProposals[0].BankReference }},
		"BurnExecuted": {1, 0, 3,
			func(p *SystemContractEventParser, l *model.Log) error {
				return p.parseBurnExecutedEvent(context.Background(), l)
			},
			func(m *mockSystemContractWriter) string { return m.burnEvents[0].WithdrawalID }},
		"ProposalExecutionSkipped": {1, 0, 3,
			func(p *SystemContractEventParser, l *model.Log) error {
				return p.parseProposalExecutionSkippedEvent(context.Background(), l)
			},
			func(m *mockSystemContractWriter) string { return m.proposalExecSkippedEvents[0].Reason }},
	}

	for event, e := range events {
		at := uint64(32 * e.head)
		for name, tc := range map[string]struct {
			offset, length *big.Int
			want           string
		}{
			"well formed":                   {num(at), num(3), "abc"},
			"length too long":               {num(at), num(33), ""},
			"length wraps around":           {num(at), num(math.MaxUint64 - 10), ""},
			"length above the uint64 range": {num(at), beyond(3), ""},
			"offset past the end":           {num(at + 64), num(3), ""},
			"offset without a length word":  {num(at + 1), num(3), ""},
			"offset wraps around":           {num(math.MaxUint64 - 10), num(3), ""},
			"offset above the uint64 range": {beyond(int64(at)), num(3), ""},
		} {
			t.Run(event+"/"+name, func(t *testing.T) {
				var data []byte
				for i := range e.head {
					v := num(1)
					if i == e.offsetAt {
						v = tc.offset
					}
					data = append(data, word(v)...)
				}
				data = append(data, word(tc.length)...)
				data = append(data, common.RightPadBytes([]byte("abc"), 32)...)
				p, m := newTestParser()
				log := &model.Log{Data: data, Topics: make([]common.Hash, e.topics)}
				require.NoError(t, e.parse(p, log))
				require.Equal(t, tc.want, e.field(m))
			})
		}
	}
}
