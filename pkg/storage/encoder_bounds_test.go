package storage

import (
	"encoding/binary"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// balanceSnapshotBytes builds a raw BalanceSnapshot value without going
// through the encoder, so tests can state arbitrary length fields.
func balanceSnapshotBytes(balanceLen uint64, balance []byte, sign byte, deltaLen uint64, delta []byte, tail int) []byte {
	buf := make([]byte, 8)
	buf = binary.BigEndian.AppendUint64(buf, balanceLen)
	buf = append(buf, balance...)
	buf = append(buf, sign)
	buf = binary.BigEndian.AppendUint64(buf, deltaLen)
	buf = append(buf, delta...)
	return append(buf, make([]byte, tail)...)
}

// decodeNoPanic runs the decoder and reports a panic as an error so a
// failing case does not crash the test binary.
func decodeNoPanic(data []byte) (snap *port.BalanceSnapshot, panicked any, err error) {
	defer func() { panicked = recover() }()
	snap, err = DecodeBalanceSnapshot(data)
	return
}

func TestDecodeBalanceSnapshotRejectsMalformedLengths(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"balance length 1<<63", balanceSnapshotBytes(1<<63, nil, 0, 0, nil, 32)},
		{"balance length max uint64", balanceSnapshotBytes(^uint64(0), nil, 0, 0, nil, 32)},
		{"balance length 1<<32", balanceSnapshotBytes(1<<32, nil, 0, 0, nil, 32)},
		{"balance length beyond remaining", balanceSnapshotBytes(1000, make([]byte, 4), 0, 0, nil, 32)},
		{"delta length 1<<63", balanceSnapshotBytes(0, nil, 0, 1<<63, nil, 32)},
		{"delta length max uint64", balanceSnapshotBytes(0, nil, 0, ^uint64(0), nil, 32)},
		{"delta length beyond remaining", balanceSnapshotBytes(0, nil, 1, 1000, make([]byte, 4), 32)},
		{"delta length leaves no room for tx hash", balanceSnapshotBytes(0, nil, 0, 2, []byte{1, 2}, 31)},
		{"balance length leaves no room for the rest", balanceSnapshotBytes(40, make([]byte, 40), 0, 0, nil, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snap, p, err := decodeNoPanic(tt.data)
			if p != nil {
				t.Fatalf("decoder panicked: %v", p)
			}
			if err == nil {
				t.Fatalf("expected an error, got snapshot %+v", snap)
			}
		})
	}
}

func TestDecodeBalanceSnapshotEveryPrefixIsSafe(t *testing.T) {
	valid, err := EncodeBalanceSnapshot(&port.BalanceSnapshot{
		BlockNumber: 7,
		Balance:     big.NewInt(1_000_000),
		Delta:       big.NewInt(-42),
		TxHash:      common.HexToHash("0x01"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < len(valid); n++ {
		_, p, derr := decodeNoPanic(valid[:n])
		if p != nil {
			t.Fatalf("prefix %d panicked: %v", n, p)
		}
		if derr == nil {
			t.Fatalf("prefix %d of %d decoded without error", n, len(valid))
		}
	}
	if _, p, derr := decodeNoPanic(valid); p != nil || derr != nil {
		t.Fatalf("full encoding: err=%v panic=%v", derr, p)
	}
}
