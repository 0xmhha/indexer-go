package abi

import (
	"context"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"
)

// Stored is where the ABIs of contracts are kept.
type Stored interface {
	ListABIs(ctx context.Context) ([]common.Address, error)
	GetABI(ctx context.Context, address common.Address) ([]byte, error)
}

// NewStoredDecoder returns a decoder holding the ABIs of src. An ABI that
// cannot be read or parsed is logged and left out, and so are all of them when
// they cannot be listed: the decoder works, and takes ABIs set later.
func NewStoredDecoder(ctx context.Context, src Stored, logger *zap.Logger) *Decoder {
	d := NewDecoder()
	addresses, err := src.ListABIs(ctx)
	if err != nil {
		logger.Warn("failed to load stored ABIs", zap.Error(err))
		return d
	}

	loaded := 0
	for _, address := range addresses {
		abiJSON, err := src.GetABI(ctx, address)
		if err != nil {
			logger.Warn("failed to get ABI", zap.String("address", address.Hex()), zap.Error(err))
			continue
		}
		if err := d.LoadABI(address, "", string(abiJSON)); err != nil {
			logger.Warn("failed to load ABI into decoder", zap.String("address", address.Hex()), zap.Error(err))
			continue
		}
		loaded++
	}

	logger.Info("loaded ABIs from storage", zap.Int("total", len(addresses)), zap.Int("loaded", loaded))
	return d
}
