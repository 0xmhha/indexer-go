package rules

import (
	"context"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

var upgradedTopic = crypto.Keccak256Hash([]byte("Upgraded(address)"))

// ProxyUpgradeSettings say what ProxyUpgrade watches.
type ProxyUpgradeSettings struct {
	// Contracts, when there are any, are the only proxies watched, and their
	// findings are high. The zero settings watch every contract.
	Contracts []common.Address
}

// ProxyUpgrade reports proxies whose implementation changed.
//
// The rule: a successful transaction of the block has an EIP-1967
// Upgraded(address indexed implementation) log, two topics and no data, of a
// watched contract. There is one finding per contract, medium, or high when
// Contracts lists the contracts watched. Its score is 1 and its evidence the
// logs, which name the implementations; past MaxEvidence the last log, which
// names the implementation in effect, takes the last place. It has no
// threshold.
//
// It misses proxies that do not log the event, changes of a beacon or of the
// admin (BeaconUpgraded, AdminChanged), and proxies of other patterns. The
// implementation slot is not read.
//
// It also reports the deployment of a proxy, whose constructor logs the event,
// planned upgrades, upgradeable beacons, and any contract that logs the event
// without being a proxy.
type ProxyUpgrade struct{ contracts watchedContracts }

// NewProxyUpgrade makes the detector. It copies the settings.
func NewProxyUpgrade(s ProxyUpgradeSettings) (*ProxyUpgrade, error) {
	contracts, err := addressSet(s.Contracts)
	if err != nil {
		return nil, fmt.Errorf("%w: contracts: %w", ErrSettings, err)
	}
	return &ProxyUpgrade{contracts: contracts}, nil
}

// ID returns "proxy-upgrade".
func (*ProxyUpgrade) ID() string { return "proxy-upgrade" }

// Version returns the version of the rule.
func (*ProxyUpgrade) Version() string { return version }

// Category returns anomaly.CategoryGovernance.
func (*ProxyUpgrade) Category() anomaly.Category { return anomaly.CategoryGovernance }

// AnalyzeBlock judges the block's Upgraded events.
func (d *ProxyUpgrade) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	return d.contracts.analyze(ctx, view, d, (*evidence).addLatest, func(l model.Log) bool {
		if !shaped(l, upgradedTopic, 2, 0) {
			return false
		}
		_, ok := topicAddress(l.Topics[1])
		return ok
	})
}
