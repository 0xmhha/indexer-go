package abi

import (
	"context"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

// storedABIs lists its addresses in order; "" is an ABI that cannot be read.
type storedABIs struct {
	addresses []common.Address
	abis      map[common.Address]string
	listErr   error
}

func (s storedABIs) ListABIs(context.Context) ([]common.Address, error) {
	return s.addresses, s.listErr
}

func (s storedABIs) GetABI(_ context.Context, address common.Address) ([]byte, error) {
	if s.abis[address] == "" {
		return nil, errors.New("unreadable")
	}
	return []byte(s.abis[address]), nil
}

// TestNewStoredDecoderLeavesOutWhatItCannotLoad: one bad ABI does not keep
// the ones after it out.
func TestNewStoredDecoderLeavesOutWhatItCannotLoad(t *testing.T) {
	const valid = `[{"type":"event","name":"E","inputs":[]}]`
	first, unreadable, invalid, last := common.Address{1}, common.Address{2}, common.Address{3}, common.Address{4}
	src := storedABIs{
		addresses: []common.Address{first, unreadable, invalid, last},
		abis:      map[common.Address]string{first: valid, invalid: "{", last: valid},
	}

	d := NewStoredDecoder(context.Background(), src, zap.NewNop())
	for address, want := range map[common.Address]bool{first: true, unreadable: false, invalid: false, last: true} {
		_, err := d.GetABI(address)
		assert.Equal(t, want, err == nil, address.Hex())
	}

	src.listErr = errors.New("unreadable")
	d = NewStoredDecoder(context.Background(), src, zap.NewNop())
	assert.NoError(t, d.LoadABI(first, "", valid), "a decoder that loaded nothing takes ABIs set later")
}
