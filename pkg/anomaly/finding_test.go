package anomaly_test

import (
	"encoding/json"
	"math"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

var (
	blockHash = common.HexToHash("0xb10c")
	txHash    = common.HexToHash("0x7a")
	account   = common.HexToAddress("0xABcd000000000000000000000000000000000001")
)

func params() anomaly.FindingParams {
	return anomaly.FindingParams{
		DetectorID:      "approval_sweep",
		DetectorVersion: "1",
		Category:        anomaly.CategoryAccountBehavior,
		Severity:        anomaly.SeverityHigh,
		Score:           1_500_000,
		ChainID:         8283,
		BlockNumber:     new(uint64(7)),
		BlockHash:       blockHash,
		Subject:         anomaly.AddressSubject(account),
		RuleKey:         "unlimited",
	}
}

func TestNewFindingRefusals(t *testing.T) {
	tests := []struct {
		name   string
		change func(*anomaly.FindingParams)
		want   error
	}{
		{"no detector id", func(p *anomaly.FindingParams) { p.DetectorID = "" }, anomaly.ErrMissingDetector},
		{"no detector version", func(p *anomaly.FindingParams) { p.DetectorVersion = "" }, anomaly.ErrMissingDetector},
		{"detector id not UTF-8", func(p *anomaly.FindingParams) { p.DetectorID = "a\xff" }, anomaly.ErrInvalidText},
		{"detector version with NUL", func(p *anomaly.FindingParams) { p.DetectorVersion = "1\x00" }, anomaly.ErrInvalidText},
		{"rule key not UTF-8", func(p *anomaly.FindingParams) { p.RuleKey = "\xc3" }, anomaly.ErrInvalidText},
		{"rule key with NUL", func(p *anomaly.FindingParams) { p.RuleKey = "a\x00b" }, anomaly.ErrInvalidText},
		{"transaction key in short hex", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{{Kind: anomaly.EvidenceTransaction, BlockHash: blockHash, Key: "0x1"}}
		}, anomaly.ErrEvidence},
		{"log key in hex", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{{Kind: anomaly.EvidenceLog, BlockHash: blockHash, Key: "0x1"}}
		}, anomaly.ErrEvidence},
		{"log key with leading zeros", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{{Kind: anomaly.EvidenceLog, BlockHash: blockHash, Key: "007"}}
		}, anomaly.ErrEvidence},
		{"no chain id", func(p *anomaly.FindingParams) { p.ChainID = 0 }, anomaly.ErrMissingChainID},
		{"no block number", func(p *anomaly.FindingParams) { p.BlockNumber = nil }, anomaly.ErrMissingBlockNumber},
		{"no block hash", func(p *anomaly.FindingParams) { p.BlockHash = common.Hash{} }, anomaly.ErrMissingBlockHash},
		{"unknown category", func(p *anomaly.FindingParams) { p.Category = "other" }, anomaly.ErrUnknownValue},
		{"no severity", func(p *anomaly.FindingParams) { p.Severity = "" }, anomaly.ErrUnknownValue},
		{"unknown evidence kind", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{{Kind: "row", BlockHash: blockHash}}
		}, anomaly.ErrEvidence},
		{"evidence without block", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{anomaly.BlockEvidence(common.Hash{})}
		}, anomaly.ErrEvidence},
		{"transaction evidence without key", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{{Kind: anomaly.EvidenceTransaction, BlockHash: blockHash}}
		}, anomaly.ErrEvidence},
		{"log evidence without key", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{{Kind: anomaly.EvidenceLog, BlockHash: blockHash}}
		}, anomaly.ErrEvidence},
		{"block evidence with key", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{{Kind: anomaly.EvidenceBlock, BlockHash: blockHash, Key: "1"}}
		}, anomaly.ErrEvidence},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := params()
			tt.change(&p)
			_, err := anomaly.NewFinding(p)
			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestNewFindingAcceptsGenesis(t *testing.T) {
	p := params()
	p.BlockNumber = new(uint64(0))
	f, err := anomaly.NewFinding(p)
	require.NoError(t, err)
	assert.Zero(t, f.BlockNumber())
}

// The golden value pins the ID encoding: stored IDs must not change.
func TestFindingIDGolden(t *testing.T) {
	f, err := anomaly.NewFinding(params())
	require.NoError(t, err)
	assert.Equal(t, "ad41b29a8c589464e09c232e50030ef4", f.ID().String())
}

func TestFindingIDInputs(t *testing.T) {
	base, err := anomaly.NewFinding(params())
	require.NoError(t, err)
	tests := []struct {
		name    string
		change  func(*anomaly.FindingParams)
		changed bool
	}{
		{"same input", func(*anomaly.FindingParams) {}, false},
		{"score", func(p *anomaly.FindingParams) { p.Score = 1 }, false},
		{"severity", func(p *anomaly.FindingParams) { p.Severity = anomaly.SeverityLow }, false},
		{"evidence", func(p *anomaly.FindingParams) {
			p.Evidence = []anomaly.EvidenceRef{anomaly.BlockEvidence(blockHash)}
		}, false},
		{"detector", func(p *anomaly.FindingParams) { p.DetectorID = "other" }, true},
		{"version", func(p *anomaly.FindingParams) { p.DetectorVersion = "2" }, true},
		{"chain", func(p *anomaly.FindingParams) { p.ChainID = 1 }, true},
		{"block hash", func(p *anomaly.FindingParams) { p.BlockHash = txHash }, true},
		{"subject", func(p *anomaly.FindingParams) { p.Subject = anomaly.TransactionSubject(txHash) }, true},
		{"rule", func(p *anomaly.FindingParams) { p.RuleKey = "" }, true},
		{"parts shifted between id and version", func(p *anomaly.FindingParams) {
			p.DetectorID, p.DetectorVersion = "approval_swee", "p1"
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := params()
			tt.change(&p)
			f, err := anomaly.NewFinding(p)
			require.NoError(t, err)
			assert.Equal(t, tt.changed, f.ID() != base.ID())
		})
	}
}

func TestFindingSortsAndCopiesEvidence(t *testing.T) {
	in := []anomaly.EvidenceRef{
		anomaly.TransactionEvidence(blockHash, txHash),
		anomaly.LogEvidence(blockHash, 2),
		anomaly.LogEvidence(blockHash, 10),
		anomaly.BlockEvidence(blockHash),
		anomaly.LogEvidence(blockHash, 2),
	}
	want := []anomaly.EvidenceRef{in[3], in[2], in[1], in[0]} // (kind, block, key) in byte order
	p := params()
	p.Evidence = in
	f, err := anomaly.NewFinding(p)
	require.NoError(t, err)
	assert.Equal(t, want, f.Evidence())

	in[0] = anomaly.EvidenceRef{}
	f.Evidence()[0] = anomaly.EvidenceRef{}
	assert.Equal(t, want, f.Evidence())
}

func TestFindingJSON(t *testing.T) {
	p := params()
	p.Evidence = []anomaly.EvidenceRef{anomaly.LogEvidence(blockHash, 2)}
	f, err := anomaly.NewFinding(p)
	require.NoError(t, err)
	got, err := json.Marshal(f)
	require.NoError(t, err)
	hash := `"0x000000000000000000000000000000000000000000000000000000000000b10c"`
	assert.JSONEq(t, `{"id":"`+f.ID().String()+`","detectorId":"approval_sweep","detectorVersion":"1",
		"category":"account_behavior","severity":"high","score":"1.500000","chainId":8283,"blockNumber":7,
		"blockHash":`+hash+`,"subject":"0xabcd000000000000000000000000000000000001","ruleKey":"unlimited",
		"evidence":[{"kind":"log","blockHash":`+hash+`,"key":"2"}]}`, string(got))
}

// Decoding into a Finding would skip the checks of NewFinding, and without a
// refusal would silently give the zero Finding.
func TestFindingIsNotDecoded(t *testing.T) {
	f, err := anomaly.NewFinding(params())
	require.NoError(t, err)
	b, err := json.Marshal(f)
	require.NoError(t, err)
	var got anomaly.Finding
	require.Error(t, json.Unmarshal(b, &got))
	assert.Zero(t, got)
}

func TestStoredValues(t *testing.T) {
	assert.Equal(t, []string{"defi_exploit", "consensus", "governance", "account_behavior", "network_dos"},
		[]string{string(anomaly.CategoryDeFiExploit), string(anomaly.CategoryConsensus), string(anomaly.CategoryGovernance),
			string(anomaly.CategoryAccountBehavior), string(anomaly.CategoryNetworkDoS)})
	assert.Equal(t, []string{"info", "low", "medium", "high", "critical"},
		[]string{string(anomaly.SeverityInfo), string(anomaly.SeverityLow), string(anomaly.SeverityMedium),
			string(anomaly.SeverityHigh), string(anomaly.SeverityCritical)})
	assert.Equal(t, []string{"block", "transaction", "log"},
		[]string{string(anomaly.EvidenceBlock), string(anomaly.EvidenceTransaction), string(anomaly.EvidenceLog)})
}

func TestScoreRatio(t *testing.T) {
	huge := new(big.Int).Lsh(big.NewInt(1), 200)
	tests := []struct {
		name     string
		num, den *big.Int
		want     string
		err      error
	}{
		{"whole", big.NewInt(3), big.NewInt(1), "3.000000", nil},
		{"truncated", big.NewInt(2), big.NewInt(3), "0.666666", nil},
		{"negative truncates toward zero", big.NewInt(-2), big.NewInt(3), "-0.666666", nil},
		{"big operands", new(big.Int).Mul(huge, big.NewInt(3)), huge, "3.000000", nil},
		{"largest", big.NewInt(math.MaxInt64), big.NewInt(anomaly.ScoreScale), "9223372036854.775807", nil},
		{"smallest", big.NewInt(math.MinInt64), big.NewInt(anomaly.ScoreScale), "-9223372036854.775808", nil},
		{"over range", huge, big.NewInt(1), "", anomaly.ErrScore},
		{"zero denominator", big.NewInt(1), big.NewInt(0), "", anomaly.ErrScore},
		{"no numerator", nil, big.NewInt(1), "", anomaly.ErrScore},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := anomaly.ScoreRatio(tt.num, tt.den)
			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.String())
		})
	}
}

// The number of left out references is reported, and is not part of the ID.
func TestFindingOmittedEvidence(t *testing.T) {
	whole, err := anomaly.NewFinding(params())
	require.NoError(t, err)
	p := params()
	p.OmittedEvidence = 3
	f, err := anomaly.NewFinding(p)
	require.NoError(t, err)
	assert.Equal(t, uint(3), f.OmittedEvidence())
	assert.Equal(t, whole.ID(), f.ID())
	b, err := json.Marshal(f)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"omittedEvidence":3`)
}
