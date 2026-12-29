// Package systemcontracts is the stablenet.system_contracts feature: it
// indexes events of StableNet's system contracts (mint, burn, governance,
// blacklist and others) and publishes them, and validator set changes, to
// the event bus.
package systemcontracts

import (
	"context"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// Name is the feature name.
const Name = "stablenet.system_contracts"

type systemContractsFeature struct{}

func (systemContractsFeature) Name() string       { return Name }
func (systemContractsFeature) Requires() []string { return nil }

func (systemContractsFeature) Register(r feature.Registrar) error {
	d := r.Deps()
	logger := d.Logger
	if logger == nil {
		logger = zap.NewNop()
	}
	store, err := sc.Open(d.Storage, logger)
	if err != nil {
		return err
	}
	parser := sc.NewSystemContractEventParser(store, logger)
	parser.SetPublisher(d.Publish)
	r.OnBlock(&handler{
		parser:    parser,
		logger:    logger,
		publishFn: d.Publish,
	})
	return nil
}

func init() { feature.Register(systemContractsFeature{}) }

type handler struct {
	parser    *sc.SystemContractEventParser
	logger    *zap.Logger
	publishFn func(events.Event) bool
}

// HandleBlock indexes the system contract events of every receipt and
// publishes validator set changes. A log that cannot be decoded is logged
// and skipped; a failure to store an event fails the block, so it is not
// committed without the event.
func (h *handler) HandleBlock(ctx context.Context, b *feature.Block) error {
	parser := h.parser.ForBlock(b.Model.Time)
	for _, receipt := range b.Receipts {
		if len(receipt.Logs) == 0 {
			continue
		}
		if err := parser.ParseAndIndexLogs(ctx, receipt.Logs); err != nil {
			return fmt.Errorf("index system contract events of %s: %w", receipt.TxHash.Hex(), err)
		}
		for _, l := range receipt.Logs {
			h.publishValidatorChange(b, l.Address, l.Topics)
		}
	}
	return nil
}

// publishValidatorChange publishes MemberAdded and MemberRemoved events of the
// GovValidator contract. The block hash comes from the model (D16).
func (h *handler) publishValidatorChange(b *feature.Block, addr common.Address, topics []common.Hash) {
	if h.publishFn == nil || addr != sc.GovValidatorAddress || len(topics) < 2 {
		return
	}
	var change string
	switch topics[0] {
	case sc.EventSigMemberAdded:
		change = "added"
	case sc.EventSigMemberRemoved:
		change = "removed"
	default:
		return
	}
	validator := common.BytesToAddress(topics[1].Bytes())
	ev := events.NewValidatorSetEvent(b.Model.Number, b.Model.Hash, change, validator, "", 0)
	if !h.publishFn(ev) {
		h.logger.Warn("Failed to publish validator set event (channel full)",
			zap.String("type", change),
			zap.String("validator", validator.Hex()),
			zap.Uint64("block", b.Model.Number),
		)
		return
	}
	h.logger.Info("Validator "+change,
		zap.String("validator", validator.Hex()),
		zap.Uint64("block", b.Model.Number),
	)
}
