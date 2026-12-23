package app

import (
	"context"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

type failingReader struct{ err error }

func (r failingReader) CallContract(context.Context, ethereum.CallMsg, interface{}) ([]byte, error) {
	return nil, r.err
}

func (r failingReader) CodeAt(context.Context, common.Address, interface{}) ([]byte, error) {
	return nil, r.err
}

// TestOrderBookCallerAnswersFixedMessage: the errors that reconciliation
// serves do not describe the node's connection.
func TestOrderBookCallerAnswersFixedMessage(t *testing.T) {
	cause := errors.New("dial placeholder-host")
	caller := publicCaller{reader: failingReader{err: cause}, logger: zap.NewNop()}
	_, err := caller.CallContract(context.Background(), ethereum.CallMsg{}, nil)
	assert.EqualError(t, err, "the node could not be read, retry later")
	assert.ErrorIs(t, err, cause)
	_, err = caller.CodeAt(context.Background(), common.Address{}, nil)
	assert.EqualError(t, err, "the node could not be read, retry later")
}
