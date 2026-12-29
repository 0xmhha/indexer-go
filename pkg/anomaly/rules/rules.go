package rules

import (
	"context"
	"errors"
	"math"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// MaxEvidence is the number of logs a finding lists at most.
const MaxEvidence = 32

// ErrSettings reports settings a detector cannot be built with.
var ErrSettings = errors.New("invalid detector settings")

// version is the version of every detector of the package. A detector whose
// judgement changes gets its own.
const version = "1"

// forEachLog calls f for every log of the successful transactions of the
// view, in block order, and ends early when ctx does.
func forEachLog(ctx context.Context, view anomaly.BlockAnalysisView, f func(anomaly.Transaction, model.Log)) error {
	for _, tx := range view.Transactions() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !tx.Succeeded {
			continue
		}
		for _, l := range tx.Logs {
			f(tx, l)
		}
	}
	return ctx.Err()
}

// shaped reports whether l is the event topic with that many topics and bytes
// of data.
func shaped(l model.Log, topic common.Hash, topics, dataBytes int) bool {
	return len(l.Topics) == topics && len(l.Data) == dataBytes && l.Topics[0] == topic
}

// topicAddress reads an address from a topic, whose first 12 bytes are zero.
func topicAddress(t common.Hash) (common.Address, bool) {
	a := common.BytesToAddress(t[:])
	return a, common.BytesToHash(a[:]) == t
}

// evidence collects the logs that support one finding.
type evidence struct {
	refs    []anomaly.EvidenceRef
	omitted uint
}

// add lists a log of the block, or counts it when the list is full. A log is
// added once.
func (e *evidence) add(view anomaly.BlockAnalysisView, l model.Log) {
	e.addRef(anomaly.LogEvidence(view.Hash(), l.Index))
}

// addRef is add for any reference.
func (e *evidence) addRef(r anomaly.EvidenceRef) {
	if len(e.refs) == MaxEvidence {
		e.omitted++
		return
	}
	e.refs = append(e.refs, r)
}

// addLatest is add, except that in a full list the log takes the last place,
// so that the list always has the last log added.
func (e *evidence) addLatest(view anomaly.BlockAnalysisView, l model.Log) {
	if len(e.refs) == MaxEvidence {
		e.omitted++
		e.refs[MaxEvidence-1] = anomaly.LogEvidence(view.Hash(), l.Index)
		return
	}
	e.add(view, l)
}

// ratio is num/den as a score, and the largest score when it does not fit.
// den is positive.
func ratio(num, den *big.Int) anomaly.Score {
	s, err := anomaly.ScoreRatio(num, den)
	if err != nil {
		return math.MaxInt64
	}
	return s
}

// judgement is what a detector says about one contract or account.
type judgement struct {
	severity anomaly.Severity
	score    anomaly.Score
	evidence evidence
}

// findings makes one finding per subject, in address order. judge returns
// false for a subject that is nothing to report.
func findings[T any](view anomaly.BlockAnalysisView, d anomaly.Detector, subjects map[common.Address]T,
	judge func(T) (judgement, bool)) ([]anomaly.Finding, error) {
	order := make([]common.Address, 0, len(subjects))
	for a := range subjects {
		order = append(order, a)
	}
	slices.SortFunc(order, common.Address.Cmp)

	var out []anomaly.Finding
	for _, a := range order {
		j, ok := judge(subjects[a])
		if !ok {
			continue
		}
		f, err := newFinding(view, d, anomaly.AddressSubject(a), j)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func newFinding(view anomaly.BlockAnalysisView, d anomaly.Detector, subject anomaly.Subject,
	j judgement) (anomaly.Finding, error) {
	return anomaly.NewFinding(anomaly.FindingParams{
		DetectorID: d.ID(), DetectorVersion: d.Version(), Category: d.Category(),
		Severity: j.severity, Score: j.score,
		ChainID: view.ChainID(), BlockNumber: new(view.Number()), BlockHash: view.Hash(),
		Subject: subject, RuleKey: d.ID(),
		Evidence: j.evidence.refs, OmittedEvidence: j.evidence.omitted,
	})
}

// blockFinding is the one finding about the block as a whole.
func blockFinding(view anomaly.BlockAnalysisView, d anomaly.Detector, j judgement) ([]anomaly.Finding, error) {
	f, err := newFinding(view, d, anomaly.Subject{}, j)
	if err != nil {
		return nil, err
	}
	return []anomaly.Finding{f}, nil
}

// ofBlock is the evidence that is the block itself.
func ofBlock(view anomaly.BlockAnalysisView) evidence {
	return evidence{refs: []anomaly.EvidenceRef{anomaly.BlockEvidence(view.Hash())}}
}

// addressSet copies the addresses, none of which may be zero.
func addressSet(list []common.Address) (map[common.Address]bool, error) {
	set := make(map[common.Address]bool, len(list))
	for _, a := range list {
		if a == (common.Address{}) {
			return nil, errors.New("zero address")
		}
		set[a] = true
	}
	return set, nil
}
