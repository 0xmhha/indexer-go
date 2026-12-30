package evmlookup

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmdata"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/projection"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

type chainHashes struct{ c *testchain.Chain }

func (h chainHashes) HashAt(_ context.Context, n uint64) (common.Hash, error) {
	return h.c.Block(n).Block.Hash(), nil
}

func captured(t *testing.T, c *testchain.Chain, chain model.FeedChain, n, generation uint64) capture.Input {
	t.Helper()
	b := c.Block(n)
	plan := evmdata.BasePlan()
	digest, e := plan.Digest()
	require.NoError(t, e)
	in := capture.Input{Manifest: model.CaptureManifest{Identity: model.CaptureIdentity{Block: model.FeedBlock{Chain: chain, Number: n, Hash: b.Block.Hash()}, Generation: generation, PlanVersion: plan.Version, PlanDigest: digest}}, ParentHash: b.Block.ParentHash()}
	for _, part := range []struct {
		kind  model.DatasetKind
		value any
	}{{model.DatasetHeaders, b.Block.Header()}, {model.DatasetBodies, b.Block.Body()}, {model.DatasetReceipts, b.Receipts}} {
		value, e := rlp.EncodeToBytes(part.value)
		require.NoError(t, e)
		in.Manifest.Datasets = append(in.Manifest.Datasets, model.DatasetEvidence{Kind: part.kind, Codec: evmdata.Codec(part.kind), Status: model.DatasetPersisted, Verification: model.VerificationCommitment, Coverage: model.DatasetCoverage{Scope: model.CoverageComplete}, Source: "fixture", Digest: sha256.Sum256(value)})
		in.Payloads = append(in.Payloads, capture.Payload{Kind: part.kind, Bytes: value})
	}
	return in
}

// A commit and a reset wake the waiting workers. The poll is an hour here, so
// only the signal can end a wait.
func TestLookupWorkersWakeOnCommit(t *testing.T) {
	for _, search := range []bool{false, true} {
		name, definition := Cursor("fixture", search)
		t.Run(name, func(t *testing.T) { wakesOnCommit(t, search, name, definition) })
	}
}

func wakesOnCommit(t *testing.T, search bool, name, definition string) {
	db, e := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, e)
	defer func() { require.NoError(t, db.Close()) }()
	c := testchain.NewChain(1, nil)
	c.AddBlock()
	chain := model.FeedChain{ID: "1", GenesisHash: c.Block(0).Block.Hash()}
	anchor := model.FeedBlock{Chain: chain, Hash: chain.GenesisHash}
	worker, e := capture.New(db, chain, chainHashes{c})
	require.NoError(t, e)
	require.NoError(t, worker.Initialize(t.Context(), evmdata.BasePlan(), anchor, nil))
	var signal projection.Signal
	writer := worker.WithCommitObserver(signal.Notify)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	waker, waiting := signal.Subscribe(), make(chan struct{}, 16)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, worker, evm.New("fixture"), search, func(ctx context.Context) error {
			select {
			case waiting <- struct{}{}:
			default:
			}
			return waker.Wait(ctx, time.Hour)
		})
	}()
	defer func() {
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
	}()
	await := func() {
		t.Helper()
		select {
		case <-waiting:
		case <-time.After(10 * time.Second):
			t.Fatal("the worker did not wait")
		}
	}
	through := func(epoch, number uint64) {
		t.Helper()
		require.Eventually(t, func() bool {
			cursor, e := worker.InitializeWorker(t.Context(), name, definition)
			return e == nil && cursor.Epoch == epoch && cursor.Through.Number == number
		}, 10*time.Second, 5*time.Millisecond)
	}
	await() // at the head
	require.NoError(t, writer.Commit(t.Context(), captured(t, c, chain, 1, 1)))
	through(1, 1)
	await()
	require.NoError(t, writer.Reset(t.Context(), 1, anchor))
	through(2, 0)
	await()
	require.NoError(t, writer.Commit(t.Context(), captured(t, c, chain, 1, 2)))
	through(2, 1)
	// The same input again signals again and changes no output.
	before, e := worker.InitializeWorker(t.Context(), name, definition)
	require.NoError(t, e)
	await()
	for len(waiting) > 0 { // left by earlier waits
		<-waiting
	}
	require.NoError(t, writer.Commit(t.Context(), captured(t, c, chain, 1, 2)))
	await()
	after, e := worker.InitializeWorker(t.Context(), name, definition)
	require.NoError(t, e)
	require.Equal(t, before, after)
}
