package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// The sizes of answers.
const (
	// maxAnswerBytes is the answer size of a server that sets none.
	maxAnswerBytes = 64 << 10
	// maxObjectBytes is the most bytes an answer's object encodes to.
	maxObjectBytes = 20 << 10
	// envelopeBytes is left for what the server writes around an answer.
	envelopeBytes = 2 << 10
	// copies is what one byte of an object costs in a tool result at most:
	// one in structuredContent and two in the escaped text.
	copies = 3
	// minObjectBytes keeps the fixed part of an answer whole; a server whose
	// answers are smaller refuses it.
	minObjectBytes = 512
	// maxListed is the most entries of a list that are encoded to see how
	// many fit; more than the largest answer holds.
	maxListed = 512
)

// Store is what the tools need of a storage. The rest is taken by type
// assertion, as ai.Store says, and also port.ExecutionCallReader, the ABI
// reader and the feature states. A store without port.RelationalReader has no
// structured query, and one without contract records no contract search.
type Store interface {
	ai.Store
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
	GetBlockByHash(ctx context.Context, hash common.Hash) (*model.Block, error)
}

// Options are what the tools take besides the store. The zero value is
// usable.
type Options struct {
	// MaxAnswerBytes is the answer size of the server; zero is 64 KiB.
	MaxAnswerBytes int
	// CoinContract is ai.Options.CoinContract.
	CoinContract *common.Address
	// QueryTimeout is how long one read of a port may take; zero is
	// ai.DefaultQueryTimeout.
	QueryTimeout time.Duration
	// Catalog is the catalog the store answers structured queries with; nil
	// is query.CoreCatalog, as for a store that sets none.
	Catalog *query.Catalog
}

// set is what the tools, resources and prompts read with.
type set struct {
	store        Store
	facade       *ai.Facade
	queryTimeout time.Duration
	// budget is the most bytes an answer's object encodes to.
	budget int
}

// Register adds the tools, resources, resource templates and prompts over
// store to cfg.
func Register(cfg *mcp.Config, store Store, opts Options) error {
	facade, err := ai.New(store, ai.Options{CoinContract: opts.CoinContract, QueryTimeout: opts.QueryTimeout})
	if err != nil {
		return fmt.Errorf("agent tools: %w", err)
	}
	s := &set{store: store, facade: facade, queryTimeout: opts.QueryTimeout, budget: objectBudget(opts.MaxAnswerBytes)}
	if s.queryTimeout <= 0 {
		s.queryTimeout = ai.DefaultQueryTimeout
	}
	cfg.Tools = append(cfg.Tools, s.statusTool(), s.blockTool(), s.bundleTool(), s.dossierTool(), s.flowTool())
	cfg.Resources = append(cfg.Resources, s.statusResource())
	cfg.Templates = append(cfg.Templates, s.abiTemplate())
	if contracts, ok := store.(contractStore); ok {
		cfg.Tools = append(cfg.Tools, s.contractsTool(contracts))
	}
	reader, relational := store.(port.RelationalReader)
	if relational {
		catalog := opts.Catalog
		if catalog == nil {
			if catalog, err = query.CoreCatalog(); err != nil {
				return fmt.Errorf("agent tools: %w", err)
			}
		}
		view := publish(catalog.Tables(), catalog.Joins())
		cfg.Tools = append(cfg.Tools, s.queryTool(reader, queryArguments{catalog: catalog, view: view}))
		cfg.Resources = append(cfg.Resources, tablesResource{s: s, p: view})
	}
	cfg.Prompts = append(cfg.Prompts, prompts(relational)...)
	return nil
}

func objectBudget(answer int) int {
	if answer <= 0 || answer > maxAnswerBytes {
		answer = maxAnswerBytes
	}
	return max(min((answer-envelopeBytes)/copies, maxObjectBytes), minObjectBytes)
}

// Head begins an answer.
type Head struct {
	Found bool `json:"found"`
	// Height is the latest indexed block when the reads began.
	Height uint64 `json:"height"`
	// Snapshot says that the store gave one generation to every read.
	Snapshot bool `json:"snapshot"`
}

// view is one request's reading of the store.
type view struct {
	head Head
	// indexed says that the store has indexed a block.
	indexed bool
}

// executionMode says that the store publishes generations.
func (s *set) executionMode() bool {
	p, ok := s.store.(port.ExecutionSnapshotPolicy)
	return ok && p.ExecutionSnapshotsEnabled()
}

// read runs fn in the store's read snapshot, if it has one, at the height
// the store is at.
func (s *set) read(ctx context.Context, fn func(context.Context, view) error) error {
	return port.WithQuerySnapshot(ctx, s.store, func(ctx context.Context) error {
		v := view{head: Head{Snapshot: s.executionMode()}, indexed: true}
		err := s.query(ctx, func(ctx context.Context) (err error) {
			v.head.Height, err = s.store.GetLatestHeight(ctx)
			return err
		})
		if errors.Is(err, port.ErrNotFound) {
			v.indexed, err = false, nil
		}
		if err != nil {
			return fmt.Errorf("read the latest height: %w", err)
		}
		return fn(ctx, v)
	})
}

// query runs one read of the store within its own time limit.
func (s *set) query(ctx context.Context, read func(context.Context) error) error {
	bounded, cancel := context.WithTimeout(ctx, s.queryTimeout)
	defer cancel()
	err := read(bounded)
	if err != nil && ctx.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", port.ErrQueryTimeout, context.DeadlineExceeded)
	}
	return err
}

// fit returns build(k) for the largest k up to n whose encoding is within the
// budget, and build(0) when none is. build(k) holds k entries of a list and
// counts the others, so a longer one is not shorter.
func fit[T any](s *set, n int, build func(k int) T) (T, error) {
	var none T
	low, high := 0, n
	for low < high {
		middle := (low + high + 1) / 2
		data, err := json.Marshal(build(middle))
		if err != nil {
			return none, fmt.Errorf("encode the answer: %w", err)
		}
		if len(data) <= s.budget {
			low = middle
		} else {
			high = middle - 1
		}
	}
	return build(low), nil
}

// Blob is the beginning of bytes of any length.
type Blob struct {
	Length int `json:"length"`
	// Preview is the hex of the first bytes.
	Preview   ai.Code `json:"preview"`
	Truncated bool    `json:"truncated"`
}

func blob(data []byte, limit int) Blob {
	n := min(len(data), limit)
	return Blob{Length: len(data), Preview: ai.Code(hexutil.Encode(data[:n])), Truncated: n < len(data)}
}

func amount(v *big.Int) ai.Amount {
	if v == nil {
		return ""
	}
	return ai.Amount(v.String())
}

// selector is the method a transaction calls, empty when it calls none.
func selector(tx *model.Transaction) ai.Code {
	if tx.To == nil || len(tx.Input) < 4 {
		return ""
	}
	return ai.Code(hexutil.Encode(tx.Input[:4]))
}
