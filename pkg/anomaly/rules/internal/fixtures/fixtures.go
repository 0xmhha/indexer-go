// Package fixtures makes small synthetic chains on which the built-in
// detectors are tried out, with a label for every block that a reader would
// call anomalous. The sets are in the packages dev, on which thresholds may be
// adjusted, and holdout, which is only reported. Every address, hash and
// amount is made up.
package fixtures

import (
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// Token is the one token of the fixtures, watched for mints and surges.
var Token = Account(0xa0)

// Account is a made-up address.
func Account(n int) common.Address { return common.BigToAddress(big.NewInt(int64(n))) }

// Fixture is one chain with its labels.
type Fixture struct {
	Name   string
	Blocks []Block
}

// Block says what happens in one block.
type Block struct {
	// Want are the ids of the detectors that should report the block. A block
	// with honest activity only has none, whatever it looks like.
	Want []string

	Moves      []int64 // Transfers of Token between two accounts
	Logs       []model.Log
	OK, Failed int // further transactions without logs
	ReorgDepth uint64
	// Signers of Validators signed, after Round failed rounds. Without
	// validators the block has no consensus record.
	Validators, Signers int
	Round               uint32
}

// Repeat is n times the blocks, in turn.
func Repeat(n int, blocks ...Block) []Block {
	out := make([]Block, 0, n)
	for i := range n {
		out = append(out, blocks[i%len(blocks)])
	}
	return out
}

var (
	transferTopic = crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)"))
	approvalTopic = crypto.Keccak256Hash([]byte("Approval(address,address,uint256)"))
)

func erc20(topic common.Hash, a, b common.Address, v *big.Int) model.Log {
	return model.Log{Address: Token, Data: common.BigToHash(v).Bytes(),
		Topics: []common.Hash{topic, common.BytesToHash(a[:]), common.BytesToHash(b[:])}}
}

// Transfer is a Transfer log of Token.
func Transfer(from, to common.Address, v int64) model.Log {
	return erc20(transferTopic, from, to, big.NewInt(v))
}

// Approval is an unlimited Approval log of Token.
func Approval(owner, spender common.Address) model.Log {
	unlimited := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	return erc20(approvalTopic, owner, spender, unlimited)
}

// Paused is a Paused(address) log.
func Paused(contract common.Address) model.Log {
	return model.Log{Address: contract, Data: make([]byte, common.HashLength),
		Topics: []common.Hash{crypto.Keccak256Hash([]byte("Paused(address)"))}}
}

// Upgraded is an EIP-1967 Upgraded log.
func Upgraded(proxy, implementation common.Address) model.Log {
	return model.Log{Address: proxy, Topics: []common.Hash{
		crypto.Keccak256Hash([]byte("Upgraded(address)")), common.BytesToHash(implementation[:])}}
}

// Views makes the blocks of the fixture, a chain from height 1.
func (f Fixture) Views() ([]anomaly.BlockAnalysisView, error) {
	var (
		out    []anomaly.BlockAnalysisView
		parent common.Hash
	)
	for i, b := range f.Blocks {
		number := uint64(i) + 1
		block := &model.Block{Number: number, Hash: common.BigToHash(new(big.Int).SetUint64(number)), ParentHash: parent}
		var receipts []*model.Receipt
		add := func(status uint64, logs []*model.Log) {
			hash := common.BigToHash(big.NewInt(int64(len(receipts) + 1)))
			block.Transactions = append(block.Transactions, &model.Transaction{Hash: hash, Value: new(big.Int)})
			receipts = append(receipts, &model.Receipt{TxHash: hash, Status: status, Logs: logs})
		}
		var logs []*model.Log
		for _, v := range b.Moves {
			l := Transfer(Account(1), Account(2), v)
			logs = append(logs, &l)
		}
		for _, l := range b.Logs {
			logs = append(logs, &l)
		}
		for i, l := range logs {
			l.Index = uint(i)
		}
		if len(logs) > 0 {
			add(model.ReceiptStatusSuccessful, logs)
		}
		for range b.OK {
			add(model.ReceiptStatusSuccessful, nil)
		}
		for range b.Failed {
			add(model.ReceiptStatusFailed, nil)
		}
		in := anomaly.BlockInput{ChainID: 1, Block: block, Receipts: receipts, ReorgDepth: b.ReorgDepth}
		if b.Validators > 0 {
			c := &anomaly.Consensus{Round: b.Round}
			for v := range b.Validators {
				c.Validators = append(c.Validators, Account(0x100+v))
			}
			c.Signers = c.Validators[:b.Signers]
			in.Consensus = c
		}
		view, err := anomaly.NewBlockAnalysisView(in)
		if err != nil {
			return nil, err
		}
		out, parent = append(out, view), block.Hash
	}
	return out, nil
}
