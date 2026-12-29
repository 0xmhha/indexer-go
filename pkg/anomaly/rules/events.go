package rules

import (
	"context"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// watchedContracts reports the contracts that logged an event a detector
// looks for: one finding per contract. With a list of contracts only those
// are reported, as high; without one every contract is, as medium. keep says
// which logs a full evidence list holds.
type watchedContracts map[common.Address]bool

func (w watchedContracts) analyze(ctx context.Context, view anomaly.BlockAnalysisView, d anomaly.Detector,
	keep func(*evidence, anomaly.BlockAnalysisView, model.Log), matches func(model.Log) bool) ([]anomaly.Finding, error) {
	severity := anomaly.SeverityMedium
	if len(w) > 0 {
		severity = anomaly.SeverityHigh
	}
	logged := map[common.Address]*evidence{}
	err := forEachLog(ctx, view, func(_ anomaly.Transaction, l model.Log) {
		if (len(w) > 0 && !w[l.Address]) || !matches(l) {
			return
		}
		e := logged[l.Address]
		if e == nil {
			e = &evidence{}
			logged[l.Address] = e
		}
		keep(e, view, l)
	})
	if err != nil {
		return nil, err
	}
	return findings(view, d, logged, func(e *evidence) (judgement, bool) {
		return judgement{severity: severity, score: anomaly.ScoreScale, evidence: *e}, true
	})
}
