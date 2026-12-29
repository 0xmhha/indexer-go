package rules

import (
	"context"
	"fmt"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// EventShape is an event by the shape of its logs.
type EventShape struct {
	// Topic is the first topic, the hash of the event's signature.
	Topic common.Hash
	// Topics is the number of topics, that one included, from 1 to 4.
	Topics int
	// DataBytes is the length of the data, a number of 32 byte words.
	DataBytes int
}

// EmergencyPauseSettings say what EmergencyPause looks for.
type EmergencyPauseSettings struct {
	// Events are the events that mean a contract was paused.
	Events []EventShape
	// Contracts, when there are any, are the only contracts watched, and
	// their findings are high.
	Contracts []common.Address
}

// DefaultEmergencyPauseSettings watch every contract for Paused(address), as
// OpenZeppelin's Pausable logs it and with the account indexed.
func DefaultEmergencyPauseSettings() EmergencyPauseSettings {
	paused := crypto.Keccak256Hash([]byte("Paused(address)"))
	return EmergencyPauseSettings{Events: []EventShape{
		{Topic: paused, Topics: 1, DataBytes: common.HashLength},
		{Topic: paused, Topics: 2},
	}}
}

// EmergencyPause reports contracts that were paused.
//
// The rule: a successful transaction of the block has a log of one of the
// Events, of a watched contract. There is one finding per contract, medium,
// or high when Contracts lists the contracts watched. Its score is 1 and its
// evidence the matching logs. It has no threshold.
//
// It misses contracts that stop without logging one of the events, such as
// with another signature, which Events can add: a chain's own contracts are
// named there and in Contracts.
//
// It also reports planned maintenance, contracts deployed in a paused state
// and any contract that logs the event without being able to pause anything.
// Unpausing is not reported.
type EmergencyPause struct {
	events    []EventShape
	contracts watchedContracts
}

// NewEmergencyPause makes the detector. It copies the settings.
func NewEmergencyPause(s EmergencyPauseSettings) (*EmergencyPause, error) {
	contracts, err := addressSet(s.Contracts)
	if err != nil {
		return nil, fmt.Errorf("%w: contracts: %w", ErrSettings, err)
	}
	if len(s.Events) == 0 {
		return nil, fmt.Errorf("%w: no events", ErrSettings)
	}
	seen := map[EventShape]bool{}
	for _, e := range s.Events {
		if e.Topic == (common.Hash{}) || e.Topics < 1 || e.Topics > 4 ||
			e.DataBytes < 0 || e.DataBytes%common.HashLength != 0 || seen[e] {
			return nil, fmt.Errorf("%w: event %s with %d topics and %d bytes", ErrSettings, e.Topic, e.Topics, e.DataBytes)
		}
		seen[e] = true
	}
	return &EmergencyPause{events: slices.Clone(s.Events), contracts: contracts}, nil
}

// ID returns "emergency-pause".
func (*EmergencyPause) ID() string { return "emergency-pause" }

// Version returns the version of the rule.
func (*EmergencyPause) Version() string { return version }

// Category returns anomaly.CategoryGovernance.
func (*EmergencyPause) Category() anomaly.Category { return anomaly.CategoryGovernance }

// AnalyzeBlock judges the block's pause events.
func (d *EmergencyPause) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	return d.contracts.analyze(ctx, view, d, (*evidence).add, func(l model.Log) bool {
		return slices.ContainsFunc(d.events, func(e EventShape) bool { return shaped(l, e.Topic, e.Topics, e.DataBytes) })
	})
}
