package app

import (
	"fmt"
	"strings"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/source/era"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	"github.com/0xmhha/indexer-go/pkg/source"
	sourcerpc "github.com/0xmhha/indexer-go/pkg/source/rpc"
)

// The declared ingest mode (indexer.mode: declared, refactoring plan R6-1)
// reads only the headers and the logs of the tables declared in
// features.records, runs only the features that need nothing else and
// serves only their APIs. With finality "finalized" it reads a range of
// blocks per eth_getLogs and stores only the blocks with declared logs.

// defaultFeatures returns the features on by default: the registered
// defaults and the profile's, none in the declared mode (the explorer
// features need whole blocks).
func (a *App) defaultFeatures(profile chains.Profile) []string {
	if a.config.DeclaredMode() {
		return nil
	}
	if profile == nil { // an API process whose node's profile was not detected
		return feature.Defaults()
	}
	return append(feature.Defaults(), profile.Features()...)
}

// checkDeclaredFeatures requires the records feature in the declared mode
// and refuses features that need more than the declared logs.
func (a *App) checkDeclaredFeatures(enabled []string) error {
	if !a.config.DeclaredMode() {
		return nil
	}
	var others []string
	hasRecords := false
	for _, name := range enabled {
		if name == records.Name {
			hasRecords = true
		}
		if !feature.IsLogsOnly(name) {
			others = append(others, name)
		}
	}
	if !hasRecords {
		return fmt.Errorf("indexer.mode declared needs features.%s with the declared sources and tables", records.Name)
	}
	if len(others) > 0 {
		return fmt.Errorf("indexer.mode declared reads only the declared logs; these features need whole blocks: %s", strings.Join(others, ", "))
	}
	return nil
}

// declaredSource returns the source the fetcher reads: in the declared
// mode the headers and declared logs of src (and of the era1 archives
// before it, when source.era_dir is set), otherwise blocks itself. It
// also starts indexing at the declared start block when indexer.start_height
// is not set.
func (a *App) declaredSource(src *sourcerpc.Source, blocks source.Source) (source.Source, error) {
	if !a.config.DeclaredMode() {
		return blocks, nil
	}
	plan, err := records.Settings(a.config.FeatureSettings)
	if err != nil {
		return nil, err
	}
	if a.config.Indexer.StartHeight == 0 {
		a.fetcher.SetStartHeight(plan.StartBlock())
	}
	a.fetcher.SetDeclared(true)
	// Finalized blocks are not reorganized: only the blocks with declared
	// logs are read and stored, a range at a time (fetch.LogRange).
	sparse := a.config.Indexer.Finality == fetch.FinalityFinalized
	a.fetcher.SetSparse(sparse)
	a.logger.Info("Declared ingest mode: reading headers and declared logs only",
		zap.Int("contracts", len(plan.Addresses())), zap.Int("events", len(plan.Topics())), zap.Uint64("start_block", plan.StartBlock()),
		zap.Bool("ranges_of_finalized_blocks", sparse))
	a.logger.Info("Declared ingest mode: transaction and receipt roots, bloom and gas used are not verified, as whole blocks are not read")
	logs := sourcerpc.NewLogs(src, plan.Addresses(), plan.Topics())
	if a.eraSource == nil {
		return logs, nil
	}
	// The archive's declared logs for history, the node's after it (the
	// join of both was checked when the archive was opened).
	return source.NewChainedLogs(era.NewLogs(a.eraSource, plan.Addresses(), plan.Topics()), logs), nil
}
