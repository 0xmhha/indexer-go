// Package token is the token.transfers feature: it indexes ERC-20 and
// ERC-721 Transfer events.
package token

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// TransfersName is the feature name.
const TransfersName = "token.transfers"

type transfersFeature struct{}

func (transfersFeature) Name() string       { return TransfersName }
func (transfersFeature) Requires() []string { return nil }
func (transfersFeature) DefaultOn() bool    { return true }

// token.transfers is order-dependent: ERC-721 transfers update the token's
// current owner, so processing an older transfer after a newer one would
// restore an old owner. It is therefore not feature.OrderIndependent.

func (transfersFeature) Register(r feature.Registrar) error {
	w, ok := r.Deps().Storage.(port.AddressIndexWriter)
	if !ok {
		return fmt.Errorf("storage does not support token transfers")
	}
	t := &transfers{w: w}
	t.excluded = ExcludedContract(r.Deps().Profile)
	r.OnBlock(t)
	return nil
}

func init() { feature.Register(transfersFeature{}) }

type transfers struct {
	w        port.AddressIndexWriter
	excluded *common.Address
}

// ExcludedContract returns the contract whose Transfer events are no token
// transfers on the profile's chain: its native coin contract, whose
// transfers are native value moves (balance.native). Nil when there is none.
func ExcludedContract(profile chains.Profile) *common.Address {
	if a, ok := chains.NativeCoinContract(profile); ok {
		return &a
	}
	return nil
}

// Transfer is a token Transfer(address,address,uint256) log. The standard is
// told apart by the number of topics: three for ERC-20 (value in the first
// word of the data, as ABI decoders read it; what follows is ignored), four
// for ERC-721 (token id as a topic).
type Transfer struct {
	Token    common.Address
	From, To common.Address
	ERC721   bool
	Value    *big.Int // ERC-20
	TokenID  *big.Int // ERC-721
}

// ReadTransfer reads a log as token.transfers does; false when the log
// is no token transfer. Transfer logs of excluded (ExcludedContract; nil for
// none) are not token transfers.
func ReadTransfer(log *model.Log, excluded *common.Address) (Transfer, bool) {
	if log == nil || len(log.Topics) == 0 || log.Topics[0].Hex() != port.ERC20TransferTopic {
		return Transfer{}, false
	}
	if excluded != nil && log.Address == *excluded {
		return Transfer{}, false
	}
	if len(log.Topics) != 3 && len(log.Topics) != 4 {
		return Transfer{}, false
	}
	t := Transfer{Token: log.Address, From: common.BytesToAddress(log.Topics[1].Bytes())}
	switch len(log.Topics) {
	case 3:
		if len(log.Data) < 32 {
			return Transfer{}, false
		}
		t.To, t.Value = common.BytesToAddress(log.Topics[2].Bytes()), new(big.Int).SetBytes(log.Data[:32])
	case 4:
		t.To, t.ERC721, t.TokenID = common.BytesToAddress(log.Topics[2].Bytes()), true, new(big.Int).SetBytes(log.Topics[3].Bytes())
	}
	return t, true
}

// TransfersKey is the artifact token.transfers leaves in a block: the ERC-20
// transfers it saved, in log order, as erc20Transfers reads them. It leaves
// none when the store would list them otherwise.
var TransfersKey = feature.NewArtifactKey[[]*port.ERC20Transfer](TransfersName)

// erc20Transfer is the stored form of the ERC-20 transfer tr read from log in b.
func erc20Transfer(b *feature.Block, log *model.Log, tr Transfer) *port.ERC20Transfer {
	return &port.ERC20Transfer{
		ContractAddress: tr.Token,
		From:            tr.From,
		To:              tr.To,
		Value:           tr.Value,
		TransactionHash: log.TxHash,
		BlockNumber:     log.BlockNumber,
		LogIndex:        log.Index,
		Timestamp:       b.Model.Time,
	}
}

// erc20Transfers returns the ERC-20 transfers of b in log order, for the
// features that run after token.transfers: the ones it handed over, or the
// ones read from the logs when it did not (a backfill of another feature
// alone). The caller must not change them.
func erc20Transfers(b *feature.Block, excluded *common.Address) []*port.ERC20Transfer {
	if handed, ok := feature.GetArtifact(b, TransfersKey); ok {
		return handed
	}
	var out []*port.ERC20Transfer
	for _, receipt := range b.Receipts {
		for _, log := range receipt.Logs {
			if tr, ok := ReadTransfer(log, excluded); ok && !tr.ERC721 {
				out = append(out, erc20Transfer(b, log, tr))
			}
		}
	}
	return out
}

// HandleBlock indexes the token transfers of a block (ReadTransfer).
func (t *transfers) HandleBlock(ctx context.Context, b *feature.Block) error {
	var saved []*port.ERC20Transfer
	// The store keys a transfer by its log's block and index and lists by log
	// index.
	asStored := true
	for _, receipt := range b.Receipts {
		for _, log := range receipt.Logs {
			tr, ok := ReadTransfer(log, t.excluded)
			if !ok {
				continue
			}
			if !tr.ERC721 {
				transfer := erc20Transfer(b, log, tr)
				if err := t.w.SaveERC20Transfer(ctx, transfer); err != nil {
					return fmt.Errorf("save ERC-20 transfer in %s: %w", log.TxHash.Hex(), err)
				}
				asStored = asStored && log.BlockNumber == b.Model.Number &&
					(len(saved) == 0 || log.Index > saved[len(saved)-1].LogIndex)
				saved = append(saved, transfer)
				continue
			}
			if err := t.w.SaveERC721Transfer(ctx, &port.ERC721Transfer{
				ContractAddress: tr.Token,
				From:            tr.From,
				To:              tr.To,
				TokenId:         tr.TokenID,
				TransactionHash: log.TxHash,
				BlockNumber:     log.BlockNumber,
				LogIndex:        log.Index,
				Timestamp:       b.Model.Time,
			}); err != nil {
				return fmt.Errorf("save ERC-721 transfer in %s: %w", log.TxHash.Hex(), err)
			}
		}
	}
	if !asStored {
		return nil
	}
	return feature.PutArtifact(b, TransfersKey, saved)
}
