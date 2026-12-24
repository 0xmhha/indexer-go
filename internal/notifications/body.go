package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// The data of a version 2 payload is chosen by the event's Go type, so
// contract creations follow transactions and token transfers follow logs:
//
//   - transaction: {"transactionHash", "transaction", "receipt"}
//   - log: the log
//   - block: {"block"}, with transaction hashes
//   - reorganization: {"seq","forkNumber","forkHash","oldHead","removed"}
//
// The values are those of pkg/core/model/jsonv2. The events of the fast
// path and of a service without the outbox hold the model values. Events of
// the change stream do not, so those are read from the store, or from the
// orphan store once a reorganization removed the block. A body that is in
// neither is null. So is a body whose stored value does not decode, since
// another attempt would meet it again; every other read failure is returned.

// bodyChunk is how many events of a batch are delivered together, which
// bounds the bodies held at once. A batch of the change stream holds up to
// stream.DefaultBatch events, and one receipt can take megabytes.
const bodyChunk = 64

// BodyReader is what version 2 payloads read from the store. A reader that
// also is a port.OrphanReader serves the blocks a reorganization removed.
type BodyReader interface {
	GetBlockByHash(ctx context.Context, hash common.Hash) (*model.Block, error)
	GetTransaction(ctx context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, error)
	GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error)
	GetReceipt(ctx context.Context, hash common.Hash) (*model.Receipt, error)
	GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error)
}

type orphanBlockReader interface {
	GetOrphanedBlock(ctx context.Context, hash common.Hash) (*port.OrphanedBlock, error)
}

// SetBodyReader sets the store version 2 payloads of change stream events
// are read from; without one their bodies are null. Call it before Start.
func (s *NotificationService) SetBodyReader(r BodyReader) { s.bodies = r }

func validatePayloadVersion(v PayloadVersion) error {
	switch v {
	case "", PayloadV1, PayloadV2:
		return nil
	}
	return fmt.Errorf("payloadVersion %q: must be %s or %s", v, PayloadV1, PayloadV2)
}

// transactionBody is the data of a transaction event.
type transactionBody struct {
	TransactionHash common.Hash     `json:"transactionHash"`
	Transaction     json.RawMessage `json:"transaction"`
	Receipt         json.RawMessage `json:"receipt"`
}

// blockBody is the data of a block event.
type blockBody struct {
	Block json.RawMessage `json:"block"`
}

// reorgBody is the data of a reorganization.
type reorgBody struct {
	Seq        hexutil.Uint64 `json:"seq"`
	ForkNumber hexutil.Uint64 `json:"forkNumber"`
	ForkHash   common.Hash    `json:"forkHash"`
	OldHead    hexutil.Uint64 `json:"oldHead"`
	Removed    []reorgBlock   `json:"removed"`
}

type reorgBlock struct {
	Number hexutil.Uint64 `json:"number"`
	Hash   common.Hash    `json:"hash"`
}

// bodySource is the model values a body is written from; all nil for a body
// that was not found.
type bodySource struct {
	tx      *model.Transaction
	at      *jsonv2.Location // nil for a transaction in no block
	receipt *model.Receipt
	block   *model.Block
}

// fillBodies sets the data of the version 2 drafts. encoded holds the data
// of the events encoded already, so each is read and encoded once and shared
// by its settings. An error is the store's: nothing was filled.
func (s *NotificationService) fillBodies(ctx context.Context, drafts []*draft, encoded map[events.Event]json.RawMessage) error {
	sources := map[events.Event]bodySource{}
	var read []events.Event // events whose source is in the store
	for _, d := range drafts {
		if d.n == nil || d.n.Payload.PayloadVersion != PayloadV2 {
			continue
		}
		if _, ok := encoded[d.event]; ok {
			continue
		}
		if _, ok := sources[d.event]; ok {
			continue
		}
		src, held := heldSource(d.event)
		sources[d.event] = src
		if !held {
			read = append(read, d.event)
		}
	}
	if len(read) > 0 && s.bodies != nil {
		if err := s.readSources(ctx, s.bodies, read, sources); err != nil {
			return fmt.Errorf("read notification bodies: %w", err)
		}
	}
	for _, d := range drafts {
		if d.n == nil || d.n.Payload.PayloadVersion != PayloadV2 {
			continue
		}
		data, ok := encoded[d.event]
		if !ok {
			data = s.encodeBody(d.event, sources[d.event])
			encoded[d.event] = data
		}
		d.n.Payload.Data = data
	}
	return nil
}

// heldSource is the source an event holds itself; false when it has to be
// read from the store.
func heldSource(event events.Event) (bodySource, bool) {
	switch e := event.(type) {
	case *events.TransactionEvent:
		if tx, receipt := e.Model(); tx != nil {
			at := &jsonv2.Location{BlockHash: e.BlockHash, BlockNumber: e.BlockNumber, Index: e.Index}
			return bodySource{tx: tx, at: at, receipt: receipt}, true
		}
		if e.BlockHash == (common.Hash{}) { // pending
			if e.Tx == nil {
				return bodySource{}, true
			}
			tx, err := gethconv.TxFromGeth(e.Tx)
			if err != nil {
				return bodySource{}, true
			}
			tx.From = e.From
			return bodySource{tx: tx}, true
		}
		return bodySource{}, false
	case *events.BlockEvent:
		b := e.ModelBlock()
		return bodySource{block: b}, b != nil
	}
	return bodySource{}, true // the event is the body
}

// undecodable reports a stored value that does not decode. Only that is met
// again by another attempt: a failure of the store itself is not, even when
// it carries a decode error, and neither is anything unknown.
func undecodable(err error) bool {
	var decode *model.DecodeError
	var store *port.StoreError
	return errors.As(err, &decode) && !errors.As(err, &store)
}

// leftOut logs a stored value that does not decode and leaves its body null.
func (s *NotificationService) leftOut(what string, hash common.Hash, err error) {
	s.logger.Error("stored value does not decode; notification body left out",
		zap.String("value", what), zap.String("hash", hash.Hex()), zap.Error(err))
}

// readSources reads the sources of transaction and block events: the
// transactions and receipts with one read each, and from the orphan store
// what the indexed chain no longer holds under the event's block hash. It
// takes no snapshot, so a reorganization between two reads shows as a block
// hash that differs.
func (s *NotificationService) readSources(ctx context.Context, r BodyReader, evs []events.Event, out map[events.Event]bodySource) error {
	var hashes []common.Hash
	for _, ev := range evs {
		if e, ok := ev.(*events.TransactionEvent); ok && !slices.Contains(hashes, e.Hash) {
			hashes = append(hashes, e.Hash)
		}
	}
	txs, receipts, err := s.readTransactions(ctx, r, hashes)
	if err != nil {
		return err
	}
	orphans := orphanBlocks{blocks: map[common.Hash]*port.OrphanedBlock{}, leftOut: s.leftOut}
	orphans.r, _ = r.(orphanBlockReader)
	for _, ev := range evs {
		switch e := ev.(type) {
		case *events.TransactionEvent:
			t, receipt := txs[e.Hash], receipts[e.Hash]
			if t.tx != nil && t.loc.BlockHash == e.BlockHash && receipt != nil && receipt.BlockHash == e.BlockHash {
				out[ev] = bodySource{
					tx: t.tx, receipt: receipt,
					at: &jsonv2.Location{BlockHash: e.BlockHash, BlockNumber: t.loc.BlockHeight, Index: uint(t.loc.TxIndex)},
				}
				continue
			}
			ob, err := orphans.get(ctx, e.BlockHash)
			if err != nil {
				return err
			}
			out[ev] = orphanSource(ob, e.Hash)
		case *events.BlockEvent:
			b, err := r.GetBlockByHash(ctx, e.Hash)
			switch {
			case undecodable(err):
				s.leftOut("block", e.Hash, err)
			case err != nil && !errors.Is(err, port.ErrNotFound):
				return err
			}
			if err != nil || b.Hash != e.Hash {
				ob, err := orphans.get(ctx, e.Hash)
				if err != nil {
					return err
				}
				b = nil
				if ob != nil {
					b = ob.Block
				}
			}
			out[ev] = bodySource{block: b}
		}
	}
	return nil
}

type storedTx struct {
	tx  *model.Transaction
	loc *port.TxLocation
}

// readTransactions reads the transactions and receipts that exist, by hash.
// One that is missing or does not decode is left out; any other failure is an
// error. A batch read reports one failure only, so after one the items it did
// not return are read alone: that names the value that does not decode, and
// shows a failure hidden behind it.
func (s *NotificationService) readTransactions(ctx context.Context, r BodyReader, hashes []common.Hash) (map[common.Hash]storedTx, map[common.Hash]*model.Receipt, error) {
	txs := map[common.Hash]storedTx{}
	receipts := map[common.Hash]*model.Receipt{}
	if len(hashes) == 0 {
		return txs, receipts, nil
	}
	list, locs, err := r.GetTransactions(ctx, hashes)
	if err != nil && !errors.Is(err, port.ErrNotFound) && !undecodable(err) {
		return nil, nil, err
	}
	for i, hash := range hashes {
		var t storedTx
		if i < len(list) && list[i] != nil && locs[i] != nil {
			t = storedTx{list[i], locs[i]}
		} else if err != nil {
			tx, loc, one := r.GetTransaction(ctx, hash)
			switch {
			case undecodable(one):
				s.leftOut("transaction", hash, one)
			case one != nil && !errors.Is(one, port.ErrNotFound):
				return nil, nil, one
			case one == nil:
				t = storedTx{tx, loc}
			}
		}
		// A reorganization during the read can leave another transaction
		// at the location.
		if t.tx != nil && t.tx.Hash == hash {
			txs[hash] = t
		}
	}
	got, err := r.GetReceipts(ctx, hashes)
	if err != nil && !errors.Is(err, port.ErrNotFound) && !undecodable(err) {
		return nil, nil, err
	}
	for i, hash := range hashes {
		var receipt *model.Receipt
		if i < len(got) {
			receipt = got[i]
		}
		// ErrNotFound means every item that failed is missing; a decode
		// failure may hide another one.
		if receipt == nil && undecodable(err) {
			one, oneErr := r.GetReceipt(ctx, hash)
			switch {
			case undecodable(oneErr):
				s.leftOut("receipt", hash, oneErr)
			case oneErr != nil && !errors.Is(oneErr, port.ErrNotFound):
				return nil, nil, oneErr
			case oneErr == nil:
				receipt = one
			}
		}
		if receipt != nil && receipt.TxHash == hash {
			receipts[hash] = receipt
		}
	}
	return txs, receipts, nil
}

// orphanBlocks reads each removed block once.
type orphanBlocks struct {
	r       orphanBlockReader // nil when the store keeps none
	blocks  map[common.Hash]*port.OrphanedBlock
	leftOut func(what string, hash common.Hash, err error)
}

// get returns the removed block, nil when the store does not keep it.
func (o orphanBlocks) get(ctx context.Context, hash common.Hash) (*port.OrphanedBlock, error) {
	if ob, ok := o.blocks[hash]; ok || o.r == nil {
		return ob, nil
	}
	ob, err := o.r.GetOrphanedBlock(ctx, hash)
	switch {
	case undecodable(err):
		o.leftOut("orphaned block", hash, err)
		ob = nil
	case errors.Is(err, port.ErrNotFound):
		ob = nil
	case err != nil:
		return nil, err
	}
	o.blocks[hash] = ob
	return ob, nil
}

// orphanSource is the source of a transaction of a removed block.
func orphanSource(ob *port.OrphanedBlock, hash common.Hash) bodySource {
	if ob == nil || ob.Block == nil {
		return bodySource{}
	}
	for i, tx := range ob.Block.Transactions {
		if tx.Hash != hash {
			continue
		}
		for _, receipt := range ob.Receipts {
			if receipt != nil && receipt.TxHash == hash {
				at := &jsonv2.Location{BlockHash: ob.Block.Hash, BlockNumber: ob.Block.Number, Index: uint(i)}
				return bodySource{tx: tx, at: at, receipt: receipt}
			}
		}
	}
	return bodySource{}
}

// encodeBody writes the data of an event. A value that cannot be written is
// a fault of the stored data that another attempt would meet again: it is
// logged and left null, and the notification is delivered.
func (s *NotificationService) encodeBody(event events.Event, src bodySource) json.RawMessage {
	failed := func(err error) {
		s.logger.Error("notification body left out", zap.String("type", string(event.Type())), zap.Error(err))
	}
	var body any
	switch e := event.(type) {
	case *events.TransactionEvent:
		b := transactionBody{TransactionHash: e.Hash}
		if src.tx != nil {
			var err error
			if b.Transaction, err = jsonv2.Transaction(src.tx, src.at, src.receipt); err != nil {
				failed(err)
			}
			if src.receipt != nil {
				if b.Receipt, err = jsonv2.Receipt(src.receipt, src.tx); err != nil {
					failed(err)
				}
			}
		}
		body = b
	case *events.BlockEvent:
		var b blockBody
		if src.block != nil {
			var err error
			if b.Block, err = jsonv2.Block(src.block, jsonv2.BlockOptions{}); err != nil {
				failed(err)
			}
		}
		body = b
	case *events.LogEvent:
		if e.Log != nil {
			data, err := jsonv2.Log(gethconv.LogFromGeth(e.Log))
			if err != nil {
				failed(err)
				break
			}
			return data
		}
	case *events.ReorgEvent:
		b := reorgBody{
			Seq: hexutil.Uint64(e.Seq), ForkNumber: hexutil.Uint64(e.ForkNumber), ForkHash: e.ForkHash,
			OldHead: hexutil.Uint64(e.OldHead), Removed: make([]reorgBlock, len(e.Removed)),
		}
		for i, r := range e.Removed {
			b.Removed[i] = reorgBlock{Number: hexutil.Uint64(r.Number), Hash: r.Hash}
		}
		body = b
	}
	data, err := json.Marshal(body)
	if err != nil {
		failed(err)
		return json.RawMessage("null")
	}
	return data
}
