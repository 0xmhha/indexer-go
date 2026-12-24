// Package subscriptiontest_test checks /graphql/ws with every subscription
// linked in: the built-in kinds and those of the extensions. It is a package
// of its own because linking an extension changes every schema of a test
// binary.
package subscriptiontest_test

import (
	"flag"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/features/dex"
	_ "github.com/0xmhha/indexer-go/internal/features/dex/api"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/x/stablenet/consensus"
	_ "github.com/0xmhha/indexer-go/x/stablenet/consensus/api"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
	_ "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts/api"
)

var update = flag.Bool("update", false, "rewrite the golden frames")

const within = 10 * time.Second

// kinds are the subscription kinds, each with the document a client without
// connection options sends.
var kinds = []struct{ kind, query string }{
	{"newBlock", `subscription { newBlock { number hash } }`},
	{"newTransaction", `subscription { newTransaction { hash } }`},
	{"newPendingTransactions", `subscription { newPendingTransactions { hash } }`},
	{"logs", `subscription { logs { address } }`},
	{"chainConfig", `subscription { chainConfig { parameter } }`},
	{"validatorSet", `subscription { validatorSet { changeType } }`},
	{"reorg", `subscription { reorg { id } }`},
	{"dexTrade", `subscription { dexTrade { price } }`},
	{"consensusBlock", `subscription { consensusBlock { blockNumber } }`},
	{"consensusFork", `subscription { consensusFork { forkBlockNumber } }`},
	{"consensusValidatorChange", `subscription { consensusValidatorChange { blockNumber } }`},
	{"consensusError", `subscription { consensusError { blockNumber } }`},
	{"systemContractEvents", `subscription { systemContractEvents { contract } }`},
}

// published are the events of the capture, each with the number of kinds
// that receive it. Their values are fixed, so the frames are too.
func published() []struct {
	event     events.Event
	receivers int
} {
	at := time.Unix(1_700_000_000, 0)
	hash := common.HexToHash("0x1234")
	addr := common.HexToAddress("0x5678")
	to := common.HexToAddress("0x9abc")
	epoch := uint64(3)
	header := &types.Header{Number: big.NewInt(9), ParentHash: hash, Coinbase: addr, Time: 1_699_999_999,
		GasLimit: 30_000_000, GasUsed: 21_000, Difficulty: big.NewInt(1), BaseFee: big.NewInt(7), Extra: []byte{1}}
	pending := types.NewTx(&types.DynamicFeeTx{Nonce: 4, Gas: 21_000, GasFeeCap: big.NewInt(10), GasTipCap: big.NewInt(2),
		To: &to, Value: big.NewInt(5)})

	list := []events.Event{
		&events.BlockEvent{Block: types.NewBlockWithHeader(header), Number: 9, Hash: hash, TxCount: 2, CreatedAt: at},
		&events.TransactionEvent{Tx: pending, Hash: pending.Hash(), BlockNumber: 9, BlockHash: hash, From: addr, To: &to, Value: "5", CreatedAt: at},
		&events.LogEvent{Log: &types.Log{Address: addr, Topics: []common.Hash{hash}, Data: []byte{1, 2}, BlockNumber: 9,
			TxHash: hash, TxIndex: 1, BlockHash: hash, Index: 3}, CreatedAt: at},
		&events.ChainConfigEvent{BlockNumber: 9, BlockHash: hash, Parameter: "gasLimit", OldValue: "1", NewValue: "2", CreatedAt: at},
		&events.ValidatorSetEvent{BlockNumber: 9, BlockHash: hash, ChangeType: "added", Validator: addr, ValidatorSetSize: 4, CreatedAt: at},
		&events.ReorgEvent{Seq: 2, ForkNumber: 7, ForkHash: hash, OldHead: 9, Removed: []events.BlockRef{{Number: 9, Hash: hash}}, CreatedAt: at},
		&dex.TradeEvent{Trade: port.DexTrade{Market: port.DexMarketKey{Address: addr}, Venue: port.DexUniswapV3, BlockNumber: 9,
			TxHash: hash, LogIndex: 1, Timestamp: 1_699_999_999, Side: port.DexSide("buy"), BaseAmount: big.NewInt(1),
			QuoteAmount: big.NewInt(2), Price: big.NewInt(3), Taker: to, SqrtPriceX96: big.NewInt(4), Tick: -5}},
		&consensus.ConsensusBlockEvent{BlockNumber: 9, BlockHash: hash, BlockTimestamp: 1_699_999_999, Round: 1, Proposer: addr,
			ValidatorCount: 4, PrepareCount: 3, CommitCount: 3, ParticipationRate: 75.5, EpochNumber: &epoch,
			EpochValidators: []common.Address{addr}},
		&consensus.ConsensusForkEvent{ForkBlockNumber: 9, ForkBlockHash: hash, Chain1Hash: hash, Chain1Height: 9, Chain2Hash: hash,
			Chain2Height: 10, DetectedAt: at},
		&consensus.ConsensusValidatorChangeEvent{BlockNumber: 9, BlockHash: hash, BlockTimestamp: 1_699_999_999, EpochNumber: 3,
			ChangeType: "added", NewValidatorCount: 5, AddedValidators: []common.Address{addr}},
		&consensus.ConsensusErrorEvent{BlockNumber: 9, BlockHash: hash, BlockTimestamp: 1_699_999_999, ErrorType: "round_change",
			Severity: "low", ErrorMessage: "round changed", Round: 1, ExpectedValidators: 4, ActualSigners: 3},
		&sc.SystemContractEvent{Contract: addr, EventName: "Mint", BlockNumber: 9, TxHash: hash, LogIndex: 2,
			Data: map[string]interface{}{"amount": "1"}, CreatedAt: at},
	}
	out := make([]struct {
		event     events.Event
		receivers int
	}, len(list))
	for i, ev := range list {
		ev.(events.Sequenced).SetSequence(uint64(i + 1))
		out[i].event, out[i].receivers = ev, 1
		if ev.Type() == events.EventTypeTransaction {
			out[i].receivers = 2 // newTransaction and newPendingTransactions
		}
	}
	return out
}

func newServer(t *testing.T, direct bool) (*events.EventBus, *graphql.SubscriptionServer, string) {
	t.Helper()
	bus := events.NewEventBus(1<<12, 1<<12)
	go bus.Run()
	t.Cleanup(bus.Stop)
	sub := graphql.NewSubscriptionServer(nil, zap.NewNop(), true)
	sub.SetDirect(direct)
	sub.SetEventBus(bus)
	t.Cleanup(sub.Close)
	srv := httptest.NewServer(sub)
	t.Cleanup(srv.Close)
	return bus, sub, "ws" + strings.TrimPrefix(srv.URL, "http")
}

func dial(t *testing.T, url string, init any) (*websocket.Conn, string) {
	t.Helper()
	d := websocket.Dialer{Subprotocols: []string{"graphql-transport-ws"}, HandshakeTimeout: within}
	conn, _, err := d.Dial(url, http.Header{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	msg := map[string]any{"type": "connection_init"}
	if init != nil {
		msg["payload"] = init
	}
	require.NoError(t, conn.WriteJSON(msg))
	return conn, read(t, conn)
}

func read(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(within)))
	_, data, err := conn.ReadMessage()
	require.NoError(t, err)
	return string(data)
}

func subscribe(t *testing.T, conn *websocket.Conn, id, query string, variables map[string]any) {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe",
		"payload": map[string]any{"query": query, "variables": variables}}))
}

// ping waits until the server handled every message sent before it: the
// client's messages are handled in order. It returns what came first.
func ping(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "ping"}))
	require.JSONEq(t, `{"type":"pong"}`, read(t, conn))
}

// TestFramesOfPlainConnections pins the bytes a connection without options
// receives for every kind, for both deliveries.
func TestFramesOfPlainConnections(t *testing.T) {
	for _, mode := range []struct {
		name   string
		direct bool
	}{{"engine", false}, {"direct", true}} {
		t.Run(mode.name, func(t *testing.T) {
			bus, _, url := newServer(t, mode.direct)
			conn, ack := dial(t, url, nil)
			frames := []string{ack}
			for _, k := range kinds {
				subscribe(t, conn, k.kind, k.query, nil)
			}
			ping(t, conn)
			for _, p := range published() {
				require.True(t, bus.Publish(p.event))
				got := make([]string, p.receivers)
				for i := range got {
					got[i] = read(t, conn)
				}
				slices.Sort(got) // direct delivery has a goroutine per subscription
				frames = append(frames, got...)
			}
			text := strings.Join(frames, "\n") + "\n"
			const golden = "testdata/frames.txt"
			if *update && !mode.direct {
				require.NoError(t, os.MkdirAll("testdata", 0o750))
				require.NoError(t, os.WriteFile(golden, []byte(text), 0o600))
			}
			want, err := os.ReadFile(golden)
			require.NoError(t, err)
			require.Equal(t, string(want), text)
		})
	}
}
