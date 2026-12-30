package tools

import (
	"context"
	"encoding/json"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/mcp"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// fakeStore holds what a test puts in it.
type fakeStore struct {
	height    uint64
	empty     bool
	execution bool
	blocks    map[uint64]*model.Block
	txs       map[common.Hash]*model.Transaction
	receipts  map[common.Hash]*model.Receipt
	index     map[common.Address][]common.Hash
	tokens    map[common.Address]*port.TokenMetadata
	verified  map[common.Address]*port.ContractVerification
	abis      map[common.Address][]byte
	states    map[string]port.FeatureState
	calls     port.ExecutionCallPage
	callsErr  error
	// fail, when set, is what the block and transaction reads return.
	fail error
	// transfers is the token transfers each account has.
	transfers int
	// hang makes those reads wait for their context to end, and hangIn the
	// read it names.
	hang   bool
	hangIn string
}

func newFake() *fakeStore {
	complete := port.FeatureState{Active: true}
	return &fakeStore{blocks: map[uint64]*model.Block{}, txs: map[common.Hash]*model.Transaction{},
		receipts: map[common.Hash]*model.Receipt{}, index: map[common.Address][]common.Hash{},
		tokens: map[common.Address]*port.TokenMetadata{}, verified: map[common.Address]*port.ContractVerification{},
		abis:   map[common.Address][]byte{},
		states: map[string]port.FeatureState{"address.index": complete, "token.transfers": complete}}
}

// slow waits for ctx to end in the read hangIn names.
func (s *fakeStore) slow(ctx context.Context, read string) error {
	if s.hangIn != read {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s *fakeStore) wait(ctx context.Context) error {
	if s.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.fail
}

func (s *fakeStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	if err := s.slow(ctx, "GetLatestHeight"); err != nil {
		return 0, err
	}
	if s.empty {
		return 0, port.ErrNotFound
	}
	return s.height, nil
}

func (s *fakeStore) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if err := s.slow(ctx, "GetBlock"); err != nil {
		return nil, err
	}
	if err := s.wait(ctx); err != nil {
		return nil, err
	}
	if b := s.blocks[height]; b != nil {
		return b, nil
	}
	return nil, port.ErrNotFound
}

func (s *fakeStore) GetBlockByHash(ctx context.Context, hash common.Hash) (*model.Block, error) {
	if err := s.slow(ctx, "GetBlockByHash"); err != nil {
		return nil, err
	}
	for _, b := range s.blocks {
		if b.Hash == hash {
			return b, s.wait(ctx)
		}
	}
	return nil, port.ErrNotFound
}

func (s *fakeStore) GetTransaction(ctx context.Context, h common.Hash) (*model.Transaction, *port.TxLocation, error) {
	if err := s.slow(ctx, "GetTransaction"); err != nil {
		return nil, nil, err
	}
	if err := s.wait(ctx); err != nil {
		return nil, nil, err
	}
	tx := s.txs[h]
	if tx == nil {
		return nil, nil, port.ErrNotFound
	}
	return tx, &port.TxLocation{BlockHeight: tx.BlockNumber, BlockHash: tx.BlockHash, TxIndex: uint64(tx.Index)}, nil
}

func (s *fakeStore) GetReceipt(ctx context.Context, h common.Hash) (*model.Receipt, error) {
	if err := s.slow(ctx, "GetReceipt"); err != nil {
		return nil, err
	}
	if r := s.receipts[h]; r != nil {
		return r, nil
	}
	return nil, port.ErrNotFound
}

func (s *fakeStore) GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	if err := s.slow(ctx, "GetTransactions"); err != nil {
		return nil, nil, err
	}
	txs, locations := make([]*model.Transaction, len(hashes)), make([]*port.TxLocation, len(hashes))
	for i, h := range hashes {
		var err error
		if txs[i], locations[i], err = s.GetTransaction(ctx, h); err != nil {
			return txs, locations, err
		}
	}
	return txs, locations, nil
}

func (s *fakeStore) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	if err := s.slow(ctx, "GetReceipts"); err != nil {
		return nil, err
	}
	out := make([]*model.Receipt, len(hashes))
	for i, h := range hashes {
		out[i] = s.receipts[h]
	}
	return out, nil
}

func (s *fakeStore) GetTransactionsByAddressNewestFirst(ctx context.Context, a common.Address, p port.Page) ([]common.Hash, string, error) {
	if err := s.slow(ctx, "GetTransactionsByAddressNewestFirst"); err != nil {
		return nil, "", err
	}
	newest := slices.Clone(s.index[a])
	slices.Reverse(newest)
	if len(newest) > p.Limit {
		return newest[:p.Limit], "more", nil
	}
	return newest, "", nil
}

// GetERC20TransfersByAddress gives every account that sends a page of
// transfers, each to another account.
func (s *fakeStore) GetERC20TransfersByAddress(ctx context.Context, a common.Address, sent bool, p port.Page) ([]*port.ERC20Transfer, string, error) {
	if err := s.slow(ctx, "GetERC20TransfersByAddress"); err != nil {
		return nil, "", err
	}
	var out []*port.ERC20Transfer
	for i := range min(s.transfers, p.Limit) {
		t := &port.ERC20Transfer{ContractAddress: address(5000 + i), From: a, To: address(100 + i), Value: big.NewInt(1),
			TransactionHash: hashOf(i), BlockNumber: s.height}
		if !sent {
			t.From, t.To = t.To, a
		}
		out = append(out, t)
	}
	return out, "", nil
}

func (s *fakeStore) GetTokenMetadata(ctx context.Context, a common.Address) (*port.TokenMetadata, error) {
	if err := s.slow(ctx, "GetTokenMetadata"); err != nil {
		return nil, err
	}
	if m := s.tokens[a]; m != nil {
		return m, nil
	}
	return nil, port.ErrNotFound
}

func (s *fakeStore) GetContractVerification(ctx context.Context, a common.Address) (*port.ContractVerification, error) {
	if err := s.slow(ctx, "GetContractVerification"); err != nil {
		return nil, err
	}
	if c := s.verified[a]; c != nil {
		return c, nil
	}
	return nil, port.ErrNotFound
}

func (s *fakeStore) GetABI(ctx context.Context, a common.Address) ([]byte, error) {
	if err := s.slow(ctx, "GetABI"); err != nil {
		return nil, err
	}
	if abi := s.abis[a]; abi != nil {
		return abi, nil
	}
	return nil, port.ErrNotFound
}

func (s *fakeStore) FeatureStates(ctx context.Context) (map[string]port.FeatureState, error) {
	if err := s.slow(ctx, "FeatureStates"); err != nil {
		return nil, err
	}
	return s.states, nil
}

func (s *fakeStore) ExecutionSnapshotsEnabled() bool { return s.execution }

func (s *fakeStore) ExecutionCalls(ctx context.Context, q port.ExecutionCallQuery) (port.ExecutionCallPage, error) {
	if err := s.slow(ctx, "ExecutionCalls"); err != nil {
		return port.ExecutionCallPage{}, err
	}
	page := s.calls
	page.Frames = page.Frames[:min(len(page.Frames), int(q.Limit))]
	return page, s.callsErr
}

// quotes is chain text in which every character has to be escaped.
var quotes = strings.Repeat(`"\`, 1024)

func address(n int) common.Address { return common.BigToAddress(big.NewInt(int64(0x1000 + n))) }

func hashOf(n int) common.Hash { return common.BigToHash(big.NewInt(int64(0x100000 + n))) }

// huge is a store with more of everything than an answer holds, the text of
// the chain all quotes. It returns the store, the account that sent the
// transactions and the first of them.
func huge() (*fakeStore, common.Address, common.Hash) {
	s := newFake()
	s.height, s.execution, s.transfers = 700, true, 100
	word := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	sender := address(0)
	block := &model.Block{Number: 700, Hash: hashOf(700), Extra: []byte(quotes), BaseFee: word}
	transferTopic := common.HexToHash(port.ERC20TransferTopic)
	var logs []*model.Log
	for i := range 600 {
		token := address(5000 + i)
		s.tokens[token] = &port.TokenMetadata{Address: token, Standard: port.TokenStandardERC20, Name: quotes, Symbol: quotes, Decimals: 18}
		logs = append(logs, &model.Log{Index: uint(i), Address: token, Data: common.BigToHash(word).Bytes(),
			Topics: []common.Hash{transferTopic, common.BytesToHash(sender.Bytes()), common.BytesToHash(address(1 + i).Bytes())}})
	}
	for i := range 600 {
		to := address(1 + i)
		tx := &model.Transaction{Hash: hashOf(i), From: sender, To: &to, Value: word, GasPrice: word, GasFeeCap: word,
			GasTipCap: word, Input: []byte(quotes), BlockHash: block.Hash, BlockNumber: 700, Index: uint(i)}
		s.txs[tx.Hash] = tx
		s.receipts[tx.Hash] = &model.Receipt{TxHash: tx.Hash, BlockHash: block.Hash, Status: model.ReceiptStatusSuccessful,
			GasUsed: 21000, EffectiveGasPrice: word}
		s.index[sender] = append(s.index[sender], tx.Hash)
		block.Transactions = append(block.Transactions, tx)
	}
	s.receipts[hashOf(0)].Logs = logs
	s.blocks[700] = block
	s.verified[sender] = &port.ContractVerification{Address: sender, IsVerified: true, Name: quotes, MatchGrade: port.MatchGradeExact}
	entries := make([]map[string]string, 600)
	for i := range entries {
		entries[i] = map[string]string{"name": quotes}
	}
	s.abis[sender], _ = json.Marshal(entries)
	for i := range 600 {
		s.states[strings.Repeat(`"`, 200)+address(i).Hex()] = port.FeatureState{Active: true}
	}
	value := execwire.Word(common.BigToHash(word))
	for i := range 64 {
		to := execwire.Address(address(i))
		s.calls.Frames = append(s.calls.Frames, port.ExecutionCall{Ordinal: uint32(i), CallFrame: execwire.CallFrame{
			Type: quotes, Error: quotes, From: execwire.Address(sender), To: &to, Value: &value, Input: []byte(quotes)}})
	}
	s.calls.Total = 1000
	return s, sender, hashOf(0)
}

func server(t testing.TB, s Store, opts Options) *mcp.Server {
	t.Helper()
	cfg := mcp.Config{Name: "test", Version: "1", Limits: mcp.Limits{MaxAnswerBytes: opts.MaxAnswerBytes}}
	require.NoError(t, Register(&cfg, s, opts))
	out, err := mcp.New(cfg)
	require.NoError(t, err)
	return out
}

const currentMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

// ask sends one request of either era, with the longest id the server takes,
// and returns the answer and its size.
func ask(t testing.TB, s *mcp.Server, current bool, method, params string) (map[string]any, int) {
	t.Helper()
	if current {
		if params != "" {
			params += ","
		}
		params += currentMeta
	}
	body := `{"jsonrpc":"2.0","id":"` + strings.Repeat("i", 250) + `","method":"` + method + `","params":{` + params + `}}`
	reply := s.Handle(context.Background(), mcp.Principal{Label: "t"}, mcp.ParseMessage([]byte(body)), true)
	var out map[string]any
	require.NoError(t, json.Unmarshal(reply.Data, &out), string(reply.Data))
	return out, len(reply.Data)
}

// call runs a tool that succeeds and returns its object.
func call(t testing.TB, s *mcp.Server, tool, arguments string) map[string]any {
	t.Helper()
	out, _ := ask(t, s, true, "tools/call", `"name":"`+tool+`","arguments":`+arguments)
	result, ok := out["result"].(map[string]any)
	require.True(t, ok, "%v", out)
	require.NotEqual(t, true, result["isError"], "%v", result["content"])
	return result["structuredContent"].(map[string]any)
}

// failure runs a tool that fails and returns what the client reads.
func failure(t testing.TB, s *mcp.Server, tool, arguments string) string {
	t.Helper()
	out, _ := ask(t, s, true, "tools/call", `"name":"`+tool+`","arguments":`+arguments)
	result, ok := out["result"].(map[string]any)
	require.True(t, ok, "%v", out)
	require.Equal(t, true, result["isError"], "%v", result)
	return result["content"].([]any)[0].(map[string]any)["text"].(string)
}
