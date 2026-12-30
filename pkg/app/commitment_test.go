package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// alteredLogNode is a node that answers block `height` with another log than
// its header commits to, until it is set honest.
type alteredLogNode struct {
	chain  *testchain.Chain
	proxy  *testchain.Tamper
	height uint64
	reads  atomic.Int64 // reads of the block's receipts
}

// alteredLogAddress is the address the altered log is reported with.
const alteredLogAddress = "0x1111111111111111111111111111111111111111"

func newAlteredLogNode(t *testing.T) *alteredLogNode {
	t.Helper()
	sc := testchain.BuildDefault()
	n := &alteredLogNode{chain: sc.Chain}
	for h := uint64(2); h < sc.Chain.Head() && n.height == 0; h++ {
		for _, r := range sc.Chain.Block(h).Receipts {
			if len(r.Logs) > 0 {
				n.height = h
			}
		}
	}
	require.NotZero(t, n.height, "a block with logs below the head")
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)
	n.proxy = testchain.NewTamper(srv.URL())
	t.Cleanup(n.proxy.Close)
	n.proxy.SetAlter(n.alter)
	return n
}

func (n *alteredLogNode) alter(method string, _ []json.RawMessage, result json.RawMessage) json.RawMessage {
	if method != "eth_getBlockReceipts" {
		return result
	}
	var receipts []map[string]any
	if json.Unmarshal(result, &receipts) != nil || len(receipts) == 0 ||
		receipts[0]["blockHash"] != n.chain.Block(n.height).Block.Hash().Hex() {
		return result
	}
	for _, r := range receipts {
		if logs, _ := r["logs"].([]any); len(logs) > 0 {
			logs[0].(map[string]any)["address"] = alteredLogAddress
			break
		}
	}
	out, err := json.Marshal(receipts)
	if err != nil {
		return result
	}
	n.reads.Add(1)
	return out
}

// requireRefusedAt waits until the block has been read more than twice, so
// that the reads were tried again, with the index stopped below it.
func (n *alteredLogNode) requireRefusedAt(t *testing.T, app *App) {
	t.Helper()
	require.Eventually(t, func() bool {
		h := indexedHeight(t, app)
		return h >= n.height || (h == n.height-1 && n.reads.Load() > 2)
	}, time.Minute, 10*time.Millisecond, "the altered block %d is read again", n.height)
	require.Equal(t, n.height-1, indexedHeight(t, app), "the altered block %d is not stored", n.height)
}

func (n *alteredLogNode) setHonest() { n.proxy.SetAlter(nil) }

// startLive builds the app against the node and runs its live loop. The
// returned function stops and shuts it down.
func (n *alteredLogNode) startLive(t *testing.T, dir string, queued bool, options ...func(*config.Config)) (*App, func()) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = n.proxy.URL()
	cfg.RPC.Timeout = 5 * time.Second
	cfg.Indexer.ChunkSize = 1
	cfg.Indexer.Workers = 2
	cfg.Indexer.AcquisitionQueue, cfg.Indexer.StatePrefetch = queued, queued
	setTestDatabase(t, cfg, dir)
	cfg.API.Enabled = false
	enableTestChainFeatures(cfg)
	for _, option := range options {
		option(cfg)
	}
	cfg.SetDefaults()
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			<-done
			app.Shutdown()
		})
	}
	t.Cleanup(stop)
	return app, stop
}

func waitHeight(t *testing.T, app *App, height uint64) {
	t.Helper()
	require.Eventually(t, func() bool {
		latest, err := app.storage.GetLatestHeight(context.Background())
		return err == nil && latest == height
	}, time.Minute, 10*time.Millisecond, "height %d indexed", height)
}

// indexedTo returns the index and the number of outbox events of an honest
// node's blocks up to height.
func indexedTo(t *testing.T, chain *testchain.Chain, height uint64) ([]testchain.Entry, int) {
	t.Helper()
	srv := testchain.NewServer(chain)
	t.Cleanup(srv.Close)
	dir := filepath.Join(t.TempDir(), "db")
	app := startApp(t, srv, dir)
	ctx := context.Background()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, height))
	events, err := app.storage.(port.Outbox).ReadOutbox(ctx, 0, 0)
	require.NoError(t, err)
	app.Shutdown()
	return dumpDir(t, dir), len(events)
}

// A block that does not match its header leaves nothing behind: not the
// block, not the cursor, no index entry and no event. The same height is read
// again and stored once the node answers as its header says. Run on both
// storage drivers.
func TestAlteredBlockIsNotStoredAndRetried(t *testing.T) {
	for name, queued := range map[string]bool{"ordered": false, "acquisition queue": true} {
		t.Run(name, func(t *testing.T) {
			node := newAlteredLogNode(t)
			before, eventsBefore := indexedTo(t, node.chain, node.height-1)
			after, eventsAfter := indexedTo(t, node.chain, node.chain.Head())
			dir := filepath.Join(t.TempDir(), "db")

			app, stop := node.startLive(t, dir, queued)
			node.requireRefusedAt(t, app)
			requireFailedStateBlockAbsent(t, app, node.chain, node.height)
			events, err := app.storage.(port.Outbox).ReadOutbox(context.Background(), 0, 0)
			require.NoError(t, err)
			require.Len(t, events, eventsBefore, "no event of the refused block")
			stop()
			require.Equal(t, before, dumpDir(t, dir), "the refused block left the index as it was")

			node.reads.Store(0)
			app, stop = node.startLive(t, dir, queued)
			node.requireRefusedAt(t, app)
			node.setHonest()
			waitHeight(t, app, node.chain.Head())
			events, err = app.storage.(port.Outbox).ReadOutbox(context.Background(), 0, 0)
			require.NoError(t, err)
			require.Len(t, events, eventsAfter)
			stop()
			require.Equal(t, after, dumpDir(t, dir), "the index of an honest node")
		})
	}
}

// The fast path sends notifications before the block is stored, and gets no
// block that was refused.
func TestRefusedBlockSendsNoFastNotification(t *testing.T) {
	for name, queued := range map[string]bool{"ordered": false, "acquisition queue": true} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var bodies []string
			var heights []uint64
			hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body struct {
					Data struct {
						BlockNumber uint64 `json:"block_number"`
					} `json:"data"`
				}
				_ = json.Unmarshal(raw, &body)
				mu.Lock()
				bodies, heights = append(bodies, string(raw)), append(heights, body.Data.BlockNumber)
				mu.Unlock()
			}))
			t.Cleanup(hook.Close)
			notified := func(height uint64) (at, above int) {
				mu.Lock()
				defer mu.Unlock()
				for _, h := range heights {
					switch {
					case h == height:
						at++
					case h > height:
						above++
					}
				}
				return at, above
			}

			node := newAlteredLogNode(t)
			// The node is honest until the setting exists, and the head
			// hides the altered block until then.
			head := node.chain.Head()
			node.chain.SetHead(node.height - 1)
			app, _ := node.startLive(t, filepath.Join(t.TempDir(), "db"), queued, func(cfg *config.Config) {
				cfg.Notifications.Enabled = true
				cfg.Notifications.Webhook.Enabled = true
				cfg.Notifications.AllowPrivateDestinations = true // the hook is a local test server
				cfg.Notifications.Queue.FlushInterval = 20 * time.Millisecond
			})
			waitHeight(t, app, node.height-1)
			svc := app.notificationService.(*notifications.NotificationService)
			_, err := svc.CreateSetting(context.Background(), &notifications.NotificationSetting{
				Name: "fast logs", Type: notifications.NotificationTypeWebhook, Enabled: true,
				Delivery:    notifications.DeliveryFast,
				EventTypes:  []notifications.EventType{notifications.EventTypeLog},
				Destination: notifications.Destination{WebhookURL: hook.URL},
			})
			require.NoError(t, err)

			node.chain.SetHead(head)
			require.Eventually(t, func() bool {
				at, _ := notified(node.height)
				return at > 0 || node.reads.Load() > 2
			}, time.Minute, 10*time.Millisecond, "the altered block is read again")
			require.Never(t, func() bool {
				at, above := notified(node.height)
				return at+above > 0
			}, 500*time.Millisecond, 20*time.Millisecond, "nothing of the refused block or after it is sent")

			node.setHonest()
			waitHeight(t, app, head)
			require.Eventually(t, func() bool {
				at, _ := notified(node.height)
				return at > 0
			}, time.Minute, 20*time.Millisecond, "the block is notified once it is accepted")
			mu.Lock()
			defer mu.Unlock()
			for _, body := range bodies {
				require.False(t, strings.Contains(strings.ToLower(body), alteredLogAddress[2:]), "a notification of the altered log: %s", body)
			}
		})
	}
}
