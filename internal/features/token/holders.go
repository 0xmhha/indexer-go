package token

import (
	"context"
	"fmt"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// HoldersName is the feature name.
const HoldersName = "token.holders"

// holderCorrections counts the holder balances set to 0 or 2^256-1 because
// the ERC-20 events add up past that bound. known_token tells the tokens the
// chain profile defines apart. A block that runs again counts again.
var holderCorrections = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "indexer_token_holder_corrections_total",
	Help: "ERC-20 holder balances set to a bound because the Transfer events add up past it.",
}, []string{"known_token"})

// holdersFeature keeps the ERC-20 holder balances from the Transfer events.
// Balances are running totals, so it is not feature.OrderIndependent: a
// backfill processes every block from the first, before ingest.
type holdersFeature struct{}

func (holdersFeature) Name() string       { return HoldersName }
func (holdersFeature) Requires() []string { return []string{TransfersName} }

func (holdersFeature) Register(r feature.Registrar) error {
	deps := r.Deps()
	w, ok := deps.Storage.(port.TokenHolderIndexWriter)
	if !ok {
		return fmt.Errorf("storage does not support token holders")
	}
	r.OnBlock(&holders{w: w, excluded: ExcludedContract(deps.Profile), known: chains.KnownTokensOf(deps.Profile, deps.ChainID)})
	return nil
}

func init() { feature.Register(holdersFeature{}) }

type holders struct {
	w        port.TokenHolderIndexWriter
	excluded *common.Address
	known    map[common.Address]chains.KnownToken
}

// HandleBlock applies the block's ERC-20 transfers to the holder balances in
// log order. Tokens that show the native balance (KnownToken.NativeView) are
// left out: native value moves and gas change them without a Transfer event.
func (h *holders) HandleBlock(ctx context.Context, b *feature.Block) error {
	ctx = port.WithHolderCorrections(ctx, func(token common.Address) {
		_, known := h.known[token]
		holderCorrections.WithLabelValues(strconv.FormatBool(known)).Inc()
	})
	for _, transfer := range erc20Transfers(b, h.excluded) {
		if h.known[transfer.ContractAddress].NativeView {
			continue
		}
		if err := h.w.ProcessERC20TransferForHolders(ctx, transfer); err != nil {
			return fmt.Errorf("holders of %s in %s: %w", transfer.ContractAddress.Hex(), transfer.TransactionHash.Hex(), err)
		}
	}
	return nil
}
