package rules_test

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules/internal/fixtures"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules/internal/fixtures/dev"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules/internal/fixtures/holdout"
)

// TestFixtureReport prints what every detector, with its default settings,
// reports about the dev and holdout fixtures:
//
//	go test -run TestFixtureReport -v ./pkg/anomaly/rules
//
// It is a report, not a gate: it fails only when a fixture cannot be read.
func TestFixtureReport(t *testing.T) {
	for _, set := range []struct {
		name     string
		fixtures []fixtures.Fixture
	}{{"dev", dev.Fixtures()}, {"holdout", holdout.Fixtures()}} {
		var hit, wrong, missed int
		for _, f := range set.fixtures {
			views, err := f.Views()
			require.NoError(t, err, f.Name)
			r, err := anomaly.NewRegistry(reportDetectors(t)...)
			require.NoError(t, err)
			var lines []string
			var fh, fw, fm int
			for i, v := range views {
				found, err := r.Analyze(context.Background(), v)
				require.NoError(t, err, f.Name)
				want := slices.Clone(f.Blocks[i].Want)
				for _, x := range found {
					verdict := "unwanted"
					if j := slices.Index(want, x.DetectorID()); j >= 0 {
						verdict, want = "expected", slices.Delete(want, j, j+1)
						fh++
					} else {
						fw++
					}
					lines = append(lines, fmt.Sprintf("    block %d: %s %s score %s (%s)",
						v.Number(), x.DetectorID(), x.Severity(), x.Score(), verdict))
				}
				for _, id := range want {
					fm++
					lines = append(lines, fmt.Sprintf("    block %d: %s (missed)", v.Number(), id))
				}
			}
			hit, wrong, missed = hit+fh, wrong+fw, missed+fm
			t.Logf("%s, %s: %d expected, %d unwanted, %d missed\n%s", set.name, f.Name, fh, fw, fm, strings.Join(lines, "\n"))
		}
		t.Logf("%s total: %d expected, %d unwanted, %d missed; precision %s, recall %s",
			set.name, hit, wrong, missed, share(hit, hit+wrong), share(hit, hit+missed))
	}
}

func share(n, of int) string {
	s, err := anomaly.ScoreRatio(big.NewInt(int64(n)), big.NewInt(int64(of)))
	if err != nil {
		return "none"
	}
	return s.String()
}

// reportDetectors are all detectors of the package with their default
// settings, which only need the token to be named.
func reportDetectors(t testing.TB) []anomaly.Detector {
	t.Helper()
	sweep, err := rules.NewApprovalSweep(rules.DefaultApprovalSweepSettings())
	require.NoError(t, err)
	pause, err := rules.NewEmergencyPause(rules.DefaultEmergencyPauseSettings())
	require.NoError(t, err)
	mintSettings := rules.DefaultLargeMintSettings()
	mintSettings.Thresholds[fixtures.Token] = big.NewInt(1_000_000)
	mint, err := rules.NewLargeMint(mintSettings)
	require.NoError(t, err)
	upgrade, err := rules.NewProxyUpgrade(rules.ProxyUpgradeSettings{})
	require.NoError(t, err)
	surgeSettings := rules.DefaultTransferSurgeSettings()
	surgeSettings.Tokens = map[common.Address]*big.Int{fixtures.Token: big.NewInt(1)}
	surge, err := rules.NewTransferSurge(surgeSettings)
	require.NoError(t, err)
	return append(blockRules(t), sweep, pause, mint, upgrade, surge)
}
