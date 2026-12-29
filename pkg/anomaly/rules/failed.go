package rules

import (
	"context"
	"fmt"
	"math/big"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// FailedTransactionsSettings say when too many transactions of a block failed.
type FailedTransactionsSettings struct {
	// MinTransactions is the number of transactions below which a block is not
	// judged, 1 or more: a few failures of a few transactions say nothing.
	MinTransactions int
	// MinPercent is the smallest share of failed transactions reported, from 1
	// to 100.
	MinPercent int
}

// DefaultFailedTransactionsSettings report blocks of 20 transactions or more
// of which 90 percent or more failed.
func DefaultFailedTransactionsSettings() FailedTransactionsSettings {
	return FailedTransactionsSettings{MinTransactions: 20, MinPercent: 90}
}

// FailedTransactions reports blocks in which most transactions failed.
//
// The rule: the block has MinTransactions transactions or more, and the failed
// ones are MinPercent of all or more. There is one finding about the block,
// medium. Its score is the share of failed transactions, up to 1, and its
// evidence the first MaxEvidence failed ones.
//
// It misses failures spread over several blocks and spam that succeeds. It
// also reports contests that all but one lose, such as a popular mint or
// arbitrage bots racing for one trade.
type FailedTransactions struct{ minTransactions, minPercent int }

// NewFailedTransactions makes the detector.
func NewFailedTransactions(s FailedTransactionsSettings) (*FailedTransactions, error) {
	if s.MinTransactions < 1 || s.MinPercent < 1 || s.MinPercent > 100 {
		return nil, fmt.Errorf("%w: %d percent of at least %d transactions", ErrSettings, s.MinPercent, s.MinTransactions)
	}
	return &FailedTransactions{minTransactions: s.MinTransactions, minPercent: s.MinPercent}, nil
}

// ID returns "failed-transactions".
func (*FailedTransactions) ID() string { return "failed-transactions" }

// Version returns the version of the rule.
func (*FailedTransactions) Version() string { return version }

// Category returns anomaly.CategoryNetworkDoS.
func (*FailedTransactions) Category() anomaly.Category { return anomaly.CategoryNetworkDoS }

// AnalyzeBlock judges the block's receipts.
func (d *FailedTransactions) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	txs := view.Transactions()
	var failed evidence
	for _, tx := range txs {
		if !tx.Succeeded {
			failed.addRef(anomaly.TransactionEvidence(view.Hash(), tx.Hash))
		}
	}
	n := len(failed.refs) + int(failed.omitted)
	if len(txs) < d.minTransactions || n*100 < d.minPercent*len(txs) {
		return nil, nil
	}
	return blockFinding(view, d, judgement{
		severity: anomaly.SeverityMedium,
		score:    ratio(big.NewInt(int64(n)), big.NewInt(int64(len(txs)))),
		evidence: failed,
	})
}
