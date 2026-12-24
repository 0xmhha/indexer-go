package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// storedLog is a custom struct for storing logs with all metadata fields
// The standard types.Log RLP encoding excludes metadata fields (BlockNumber, TxHash, etc.)
// because they have `rlp:"-"` tags
type storedLog struct {
	// Core fields (included in consensus)
	Address common.Address
	Topics  []common.Hash
	Data    []byte

	// Metadata fields (excluded from RLP in types.Log but we need to store them)
	BlockNumber uint64
	TxHash      common.Hash
	TxIndex     uint
	BlockHash   common.Hash
	Index       uint
	Removed     bool
}

// EncodeLog encodes a log using RLP with all metadata fields preserved
// Note: The standard types.Log RLP encoding excludes BlockNumber, TxHash, TxIndex,
// BlockHash, Index, and Removed fields. We use a custom struct to include them.
func EncodeLog(log *types.Log) ([]byte, error) {
	if log == nil {
		return nil, fmt.Errorf("log cannot be nil")
	}

	// Convert to our storage format that includes all fields
	stored := storedLog{
		Address:     log.Address,
		Topics:      log.Topics,
		Data:        log.Data,
		BlockNumber: log.BlockNumber,
		TxHash:      log.TxHash,
		TxIndex:     log.TxIndex,
		BlockHash:   log.BlockHash,
		Index:       log.Index,
		Removed:     log.Removed,
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, stored); err != nil {
		return nil, fmt.Errorf("failed to encode log: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeLog decodes a log from RLP with all metadata fields restored
func DecodeLog(data []byte) (*types.Log, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var stored storedLog
	if err := rlp.DecodeBytes(data, &stored); err != nil {
		return nil, fmt.Errorf("failed to decode log: %w", err)
	}

	// Convert back to types.Log
	log := &types.Log{
		Address:     stored.Address,
		Topics:      stored.Topics,
		Data:        stored.Data,
		BlockNumber: stored.BlockNumber,
		TxHash:      stored.TxHash,
		TxIndex:     stored.TxIndex,
		BlockHash:   stored.BlockHash,
		Index:       stored.Index,
		Removed:     stored.Removed,
	}

	return log, nil
}

// EncodeTxLocation encodes a TxLocation using RLP
func EncodeTxLocation(loc *port.TxLocation) ([]byte, error) {
	if loc == nil {
		return nil, fmt.Errorf("location cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, loc); err != nil {
		return nil, fmt.Errorf("failed to encode location: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeTxLocation decodes a TxLocation from RLP
func DecodeTxLocation(data []byte) (*port.TxLocation, error) {
	if len(data) == 0 {
		return nil, &model.DecodeError{Err: fmt.Errorf("data cannot be empty")}
	}

	var loc port.TxLocation
	if err := rlp.DecodeBytes(data, &loc); err != nil {
		return nil, &model.DecodeError{Err: fmt.Errorf("failed to decode location: %w", err)}
	}

	return &loc, nil
}

// EncodeBalanceSnapshot encodes a BalanceSnapshot
// Format: blockNumber (8 bytes) + balance bytes length (8 bytes) + balance bytes + delta bytes length (8 bytes) + delta bytes + txHash (32 bytes)
func EncodeBalanceSnapshot(snapshot *port.BalanceSnapshot) ([]byte, error) {
	if snapshot == nil {
		return nil, fmt.Errorf("snapshot cannot be nil")
	}

	// Encode balance
	balanceBytes := []byte{}
	if snapshot.Balance != nil {
		balanceBytes = snapshot.Balance.Bytes()
	}

	// Encode delta
	deltaBytes := []byte{}
	deltaSign := byte(0)
	if snapshot.Delta != nil {
		if snapshot.Delta.Sign() < 0 {
			deltaSign = 1
			deltaBytes = new(big.Int).Abs(snapshot.Delta).Bytes()
		} else {
			deltaBytes = snapshot.Delta.Bytes()
		}
	}

	// Calculate total size
	totalSize := 8 + 8 + len(balanceBytes) + 1 + 8 + len(deltaBytes) + 32

	buf := make([]byte, totalSize)
	offset := 0

	// Write block number
	binary.BigEndian.PutUint64(buf[offset:offset+8], snapshot.BlockNumber)
	offset += 8

	// Write balance length
	binary.BigEndian.PutUint64(buf[offset:offset+8], uint64(len(balanceBytes)))
	offset += 8

	// Write balance bytes
	copy(buf[offset:offset+len(balanceBytes)], balanceBytes)
	offset += len(balanceBytes)

	// Write delta sign
	buf[offset] = deltaSign
	offset++

	// Write delta length
	binary.BigEndian.PutUint64(buf[offset:offset+8], uint64(len(deltaBytes)))
	offset += 8

	// Write delta bytes
	copy(buf[offset:offset+len(deltaBytes)], deltaBytes)
	offset += len(deltaBytes)

	// Write transaction hash
	copy(buf[offset:offset+32], snapshot.TxHash[:])

	return buf, nil
}

// ErrMalformedBalanceSnapshot is returned when a stored BalanceSnapshot value
// is truncated or carries a length field larger than the remaining bytes.
var ErrMalformedBalanceSnapshot = errors.New("malformed balance snapshot")

// takeLenPrefixed reads an 8-byte big-endian length at data[offset:] and the
// bytes it covers. The length is compared with the remaining input as a
// uint64 before any conversion to int, so a huge value cannot overflow.
// It returns the payload and the offset after it.
func takeLenPrefixed(data []byte, offset int, field string) ([]byte, int, error) {
	if len(data)-offset < 8 {
		return nil, 0, fmt.Errorf("%w: data too short for %s length", ErrMalformedBalanceSnapshot, field)
	}
	n := binary.BigEndian.Uint64(data[offset : offset+8])
	offset += 8
	if n > uint64(len(data)-offset) {
		return nil, 0, fmt.Errorf("%w: invalid %s length: %d", ErrMalformedBalanceSnapshot, field, n)
	}
	end := offset + int(n)
	return data[offset:end], end, nil
}

// DecodeBalanceSnapshot decodes a BalanceSnapshot. It returns an error
// wrapping ErrMalformedBalanceSnapshot for truncated or inconsistent input and
// never panics on arbitrary bytes.
func DecodeBalanceSnapshot(data []byte) (*port.BalanceSnapshot, error) {
	if len(data) < 8+8+1+8+32 {
		return nil, fmt.Errorf("%w: data too short: %d bytes", ErrMalformedBalanceSnapshot, len(data))
	}

	blockNumber := binary.BigEndian.Uint64(data[:8])
	offset := 8

	balanceBytes, offset, err := takeLenPrefixed(data, offset, "balance")
	if err != nil {
		return nil, err
	}
	balance := new(big.Int).SetBytes(balanceBytes)

	if offset >= len(data) {
		return nil, fmt.Errorf("%w: data too short for delta sign", ErrMalformedBalanceSnapshot)
	}
	deltaSign := data[offset]
	offset++

	deltaBytes, offset, err := takeLenPrefixed(data, offset, "delta")
	if err != nil {
		return nil, err
	}
	delta := new(big.Int).SetBytes(deltaBytes)
	if deltaSign == 1 {
		delta.Neg(delta)
	}

	if len(data)-offset < common.HashLength {
		return nil, fmt.Errorf("%w: data too short for tx hash", ErrMalformedBalanceSnapshot)
	}
	var txHash common.Hash
	copy(txHash[:], data[offset:offset+common.HashLength])

	return &port.BalanceSnapshot{
		BlockNumber: blockNumber,
		Balance:     balance,
		Delta:       delta,
		TxHash:      txHash,
	}, nil
}

// EncodeBigInt encodes a big.Int to bytes
func EncodeBigInt(n *big.Int) []byte {
	if n == nil {
		return []byte{}
	}
	return n.Bytes()
}

// DecodeBigInt decodes bytes to a big.Int
func DecodeBigInt(data []byte) *big.Int {
	if len(data) == 0 {
		return big.NewInt(0)
	}
	return new(big.Int).SetBytes(data)
}
