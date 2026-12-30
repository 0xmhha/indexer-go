package rpc

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/0xmhha/indexer-go/pkg/chains"
)

// The labels are the four compared header values, the 256 transaction type
// bytes and the seven position fields, so what a node sends cannot add labels.
var (
	commitmentMismatches = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "indexer_block_commitment_mismatches_total",
		Help: "Reads of a block refused because its data does not match its header, by header value; every attempt counts",
	}, []string{"commitment"})
	commitmentsUnverified = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "indexer_block_commitment_unverified_total",
		Help: "Blocks read without comparing a header value because of an unknown transaction type, by header value",
	}, []string{"commitment"})
	unsupportedTxTypes = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "indexer_block_commitment_unsupported_tx_types_total",
		Help: "Reads of a block refused because of a transaction type the chain profile does not support, by type; every attempt counts",
	}, []string{"tx_type"})
	positionsReplaced = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "indexer_block_position_values_replaced_total",
		Help: "Blocks in which a node's position of a receipt or log differed from the verified block and was replaced, by field",
	}, []string{"field"})
)

func txTypeLabel(typ uint8) string { return fmt.Sprintf("0x%02x", typ) }

// countRefusal counts an error of chains.VerifyCommitments.
func countRefusal(err error) {
	var mismatch *chains.CommitmentError
	var unsupported *chains.UnsupportedTxTypeError
	switch {
	case errors.As(err, &mismatch):
		commitmentMismatches.WithLabelValues(string(mismatch.Commitment)).Inc()
	case errors.As(err, &unsupported):
		unsupportedTxTypes.WithLabelValues(txTypeLabel(unsupported.Type)).Inc()
	}
}

func countUnverified(skipped []chains.Commitment) {
	for _, c := range skipped {
		commitmentsUnverified.WithLabelValues(string(c)).Inc()
	}
}
