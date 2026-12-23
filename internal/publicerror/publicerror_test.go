package publicerror_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func TestText(t *testing.T) {
	_, numErr := strconv.Atoi("x")
	_, hexErr := hex.DecodeString("zz")
	jsonErr := json.Unmarshal([]byte("{"), new(any))
	driver := errors.New("dial placeholder-host")
	store := &port.StoreError{Cause: driver}
	network := &url.Error{Op: "Post", URL: "http://placeholder-host/p", Err: driver}
	node := rpcproxy.PublicError(network)

	kept := []error{
		errors.New("invalid address"),
		fmt.Errorf("invalid number: %w", numErr),
		fmt.Errorf("failed to get block: %w", port.ErrNotFound),
		errors.Join(port.ErrNotFound, port.ErrClosed),
		context.Canceled, context.DeadlineExceeded, ethereum.NotFound,
		rpc.ErrNoResult,
		fmt.Errorf("live balance: %w", node),
		&verification.CheckError{Err: store},
		publicerror.Input(fmt.Errorf("bad ABI: %w", jsonErr)),
		fmt.Errorf("params: %w", publicerror.Input(hexErr)),
	}
	for _, err := range kept {
		assert.Equal(t, err.Error(), publicerror.Text(err), "%T", err)
	}

	refused := []error{
		store,
		fmt.Errorf("failed to get block: %w", store),
		errors.Join(port.ErrNotFound, store),
		fmt.Errorf("%w and %w", port.ErrNotFound, network),
		network,
		&net.OpError{Op: "dial", Err: driver},
		&fs.PathError{Op: "open", Path: "/placeholder", Err: driver},
		jsonErr, hexErr,
		struct{ error }{driver},          // an unnamed type has no package
		fmt.Errorf("decode: %w", hexErr), // a foreign cause
	}
	for i, err := range refused {
		assert.Equal(t, publicerror.Internal, publicerror.Text(err), "%d %T", i, err)
	}
	assert.Equal(t, "", publicerror.Text(nil))
}

func TestLog(t *testing.T) {
	network := &url.Error{Op: "Post", URL: "http://placeholder-user@host/placeholder-path", Err: errors.New("refused")}
	for _, err := range []error{
		fmt.Errorf("call: %w", network),
		fmt.Errorf("call: %w", rpcproxy.PublicError(network)),
		&verification.CheckError{Err: &port.StoreError{Cause: network}},
	} {
		text := publicerror.Log(err).Error()
		assert.Contains(t, text, "refused", "the cause is logged")
		assert.NotContains(t, text, "placeholder")
		assert.ErrorIs(t, publicerror.Log(err), network.Err)
	}
	assert.NoError(t, publicerror.Log(nil))
}
