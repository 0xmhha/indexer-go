package graphql

import (
	"errors"
	"fmt"
	"sync"

	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

func (s *Schema) orphans() (port.OrphanReader, error) {
	r, ok := s.storage.(port.OrphanReader)
	if !ok {
		return nil, fmt.Errorf("storage does not keep orphaned blocks")
	}
	return r, nil
}

func (s *Schema) resolveReorgs(p graphql.ResolveParams) (interface{}, error) {
	r, err := s.orphans()
	if err != nil {
		return nil, err
	}
	limit, _ := p.Args["limit"].(int)
	offset, _ := p.Args["offset"].(int)
	if limit <= 0 || limit > 1000 {
		limit = reorgsDefaultLimit
	}
	if offset < 0 {
		offset = 0
	}
	reorgs, _, err := r.GetReorgs(p.Context, port.Page{Limit: limit, Offset: offset})
	if err != nil {
		return nil, err
	}
	out := make([]interface{}, len(reorgs))
	for i, rg := range reorgs {
		out[i] = reorgToMap(rg)
	}
	return out, nil
}

func (s *Schema) resolveReorg(p graphql.ResolveParams) (interface{}, error) {
	r, err := s.orphans()
	if err != nil {
		return nil, err
	}
	idStr, _ := p.Args["id"].(string)
	id, err := argUint("id", idStr, "invalid reorg id")
	if err != nil {
		return nil, err
	}
	rg, err := r.GetReorg(p.Context, id)
	if errors.Is(err, port.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return reorgToMap(rg), nil
}

func (s *Schema) resolveOrphanedBlocks(p graphql.ResolveParams) (interface{}, error) {
	r, err := s.orphans()
	if err != nil {
		return nil, err
	}
	numStr, _ := p.Args["number"].(string)
	n, err := argUint("number", numStr, "invalid block number")
	if err != nil {
		return nil, err
	}
	obs, err := r.GetOrphanedBlocksAt(p.Context, n)
	if err != nil {
		return nil, err
	}
	out := make([]interface{}, len(obs))
	for i, ob := range obs {
		out[i] = s.orphanedBlockToMap(p, r, ob)
	}
	return out, nil
}

func (s *Schema) resolveOrphanedBlock(p graphql.ResolveParams) (interface{}, error) {
	r, err := s.orphans()
	if err != nil {
		return nil, err
	}
	hashStr, _ := p.Args["hash"].(string)
	ob, err := r.GetOrphanedBlock(p.Context, argHashLenient(hashStr))
	if errors.Is(err, port.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.orphanedBlockToMap(p, r, ob), nil
}

func (s *Schema) resolveOrphanedTransaction(p graphql.ResolveParams) (interface{}, error) {
	r, err := s.orphans()
	if err != nil {
		return nil, err
	}
	hashStr, _ := p.Args["hash"].(string)
	txHash := argHashLenient(hashStr)
	obs, err := r.GetOrphanedTransaction(p.Context, txHash)
	if err != nil {
		return nil, err
	}

	// Where the transaction is canonical now, if anywhere.
	var reincluded interface{}
	if _, loc, err := s.storage.GetTransaction(p.Context, txHash); err == nil {
		reincluded = blockRefToMap(loc.BlockHeight, loc.BlockHash)
	} else if !errors.Is(err, port.ErrNotFound) {
		return nil, err
	}

	out := make([]interface{}, 0, len(obs))
	for _, ob := range obs {
		for i, tx := range ob.Block.Transactions {
			if tx.Hash != txHash {
				continue
			}
			txMap := s.transactionToMap(tx, &port.TxLocation{BlockHeight: ob.Block.Number, BlockHash: ob.Block.Hash, TxIndex: uint64(i)})
			var receipt interface{}
			if i < len(ob.Receipts) {
				receipt = s.receiptToMap(gethconv.ReceiptToGeth(ob.Receipts[i]))
			}
			txMap[txKeyReceipt] = receipt
			out = append(out, map[string]interface{}{
				"transaction":  txMap,
				"receipt":      receipt,
				"block":        blockRefToMap(ob.Block.Number, ob.Block.Hash),
				"reorgId":      fmt.Sprintf("%d", ob.ReorgSeq),
				"reincludedIn": reincluded,
			})
		}
	}
	return out, nil
}

func (s *Schema) orphanedBlockToMap(p graphql.ResolveParams, r port.OrphanReader, ob *port.OrphanedBlock) map[string]interface{} {
	receipts := make([]interface{}, len(ob.Receipts))
	for i, rc := range ob.Receipts {
		receipts[i] = s.receiptToMap(gethconv.ReceiptToGeth(rc))
	}
	var reorg interface{}
	if rg, err := r.GetReorg(p.Context, ob.ReorgSeq); err == nil {
		reorg = reorgToMap(rg)
	}
	return map[string]interface{}{
		"block":    s.orphanedBlockBody(ob),
		"receipts": receipts,
		"reorg":    reorg,
	}
}

func blockRefToMap(number uint64, hash common.Hash) map[string]interface{} {
	return map[string]interface{}{"number": fmt.Sprintf("%d", number), "hash": hash.Hex()}
}

func reorgToMap(r *port.Reorg) map[string]interface{} {
	removed := make([]interface{}, len(r.Removed))
	for i, b := range r.Removed {
		removed[i] = blockRefToMap(b.Number, b.Hash)
	}
	return map[string]interface{}{
		"id":            fmt.Sprintf("%d", r.Seq),
		"forkNumber":    fmt.Sprintf("%d", r.ForkNumber),
		"forkHash":      r.ForkHash.Hex(),
		"oldHead":       fmt.Sprintf("%d", r.OldHead),
		"depth":         len(r.Removed),
		"removedBlocks": removed,
		"detectedAt":    fmt.Sprintf("%d", r.DetectedAt),
	}
}

// reorgEventToMap is the payload of the reorg subscription.
func reorgEventToMap(e *events.ReorgEvent) map[string]interface{} {
	removed := make([]interface{}, len(e.Removed))
	for i, b := range e.Removed {
		removed[i] = blockRefToMap(b.Number, b.Hash)
	}
	return map[string]interface{}{
		"id":            fmt.Sprintf("%d", e.Seq),
		"forkNumber":    fmt.Sprintf("%d", e.ForkNumber),
		"forkHash":      e.ForkHash.Hex(),
		"oldHead":       fmt.Sprintf("%d", e.OldHead),
		"depth":         len(e.Removed),
		"removedBlocks": removed,
		"detectedAt":    fmt.Sprintf("%d", e.CreatedAt.Unix()),
	}
}

// orphanedBlockBody is the Block of a removed block. Its transactions answer
// the receipts they had there, never those of the canonical chain.
func (s *Schema) orphanedBlockBody(ob *port.OrphanedBlock) map[string]interface{} {
	block := s.blockToMap(ob.Block)
	transactions, ok := block["transactions"].(func() interface{})
	if !ok {
		return block
	}
	block["transactions"] = sync.OnceValue(func() interface{} {
		out := transactions()
		list, _ := out.([]interface{})
		for i, item := range list {
			tx, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			tx[txKeyReceipt] = nil
			if i < len(ob.Receipts) {
				tx[txKeyReceipt] = s.receiptToMap(gethconv.ReceiptToGeth(ob.Receipts[i]))
			}
		}
		return out
	})
	return block
}
