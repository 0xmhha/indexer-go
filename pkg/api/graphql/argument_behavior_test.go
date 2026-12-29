package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// The behaviour file pins, for every argument of every resolver, what each
// input is turned into (the values handed to the storage and the services)
// and the message of a refusal. It was written before the argument helpers
// existed. Regenerate it only when the behaviour is meant to change.
var updateArgumentBehaviour = flag.Bool("update-arguments", false, "rewrite testdata/argument_behavior.txt")

const argumentBehaviourFile = "testdata/argument_behavior.txt"

// The file names the digits of the sample address and hash instead of
// repeating them: a long hex string next to an argument called token reads
// as a credential to secret scanners.
var sampleDigits = strings.NewReplacer(
	goodAddress[2:], "<ADDRESS>", strings.ToLower(goodAddress[2:]), "<address>",
	goodHash[2:], "<hash>", strings.ToUpper(goodHash[2:]), "<HASH>",
	badChecksum[2:], "<bad checksum>",
	goodAddress[2:len(goodAddress)-1], "<ADDRESS less a digit>", goodHash[2:len(goodHash)-1], "<hash less a digit>",
)

var errRecorded = errors.New("recorded")

// argumentRecorder is a storage that records what it is asked for.
type argumentRecorder struct {
	port.QueryStore
	calls []string
}

func (r *argumentRecorder) record(method string, args ...any) {
	encoded, err := json.Marshal(args)
	if err != nil {
		encoded = []byte(err.Error())
	}
	r.calls = append(r.calls, method+string(encoded))
}

// GetLatestHeight succeeds, so that resolvers reach the reads that take
// their arguments.
func (r *argumentRecorder) GetLatestHeight(context.Context) (uint64, error) { return 100, nil }

// argumentNotifications records like argumentRecorder.
type argumentNotifications struct {
	notifications.Service
	*argumentRecorder
}

func (r *argumentNotifications) record(method string, args ...any) {
	r.argumentRecorder.record(method, args...)
}

const (
	goodAddress = "0x52908400098527886E0F7030069857D2E4169EE7"
	// badChecksum is goodAddress with one letter in the wrong case.
	badChecksum = "0x52908400098527886e0F7030069857D2E4169EE7"
	goodHash    = "0x88df016429689c079f3b2f6ad39fa052532c56795b733da78a91ebe6a713944b"
)

type argumentKind int

const (
	kindAddress argumentKind = iota
	kindHash
	kindNumber
	kindText
	kindFlag
)

// inputs returns the values tried for an argument of the kind; nil stands
// for a missing argument.
func (k argumentKind) inputs() []any {
	switch k {
	case kindAddress, kindHash:
		good, short := goodAddress, "0x1234"
		if k == kindHash {
			good = goodHash
		}
		digits := good[2:]
		return []any{
			nil, 7, "", good, strings.ToLower(good), "0x" + strings.ToUpper(digits), "0X" + digits, digits,
			badChecksum, short, "0x", "0x1", good + "ab", "0x" + strings.Repeat("z", len(digits)),
			good[:len(good)-1] + "g", "hello", " " + good, good + " ", "-1", "+1",
		}
	case kindNumber:
		return []any{
			nil, 7, "", "0", "7", "007", "0x10", "10", "+1", "-1", "1.5", "1e3", " 1", "1 ", "1_000", "abc",
			"18446744073709551615", "18446744073709551616", "999999999999999999999999999999999999",
		}
	case kindText:
		return []any{nil, 7, "", "x", " "}
	default:
		return []any{nil}
	}
}

type argumentCase struct {
	name    string
	resolve func(s *Schema) graphql.FieldResolveFn
	// valid holds an accepted value for every argument.
	valid map[string]any
	// tried maps an argument (a dot separates an input object's field) to
	// its kind.
	tried []triedArgument
}

type triedArgument struct {
	path string
	kind argumentKind
}

type args = map[string]any

func tried(pathsAndKinds ...any) []triedArgument {
	var out []triedArgument
	for i := 0; i < len(pathsAndKinds); i += 2 {
		out = append(out, triedArgument{pathsAndKinds[i].(string), pathsAndKinds[i+1].(argumentKind)})
	}
	return out
}

type resolver = func(s *Schema) graphql.FieldResolveFn

func parsed(parse func(graphql.ResolveParams) (any, error)) resolver {
	return func(s *Schema) graphql.FieldResolveFn {
		return func(p graphql.ResolveParams) (any, error) {
			out, err := parse(p)
			if err == nil {
				s.storage.(*argumentRecorder).record("parsed", out)
			}
			return nil, err
		}
	}
}

func argumentCases() []argumentCase {
	var cases []argumentCase
	add := func(name string, r resolver, valid args, t []triedArgument) {
		cases = append(cases, argumentCase{name, r, valid, t})
	}
	address := func(name, arg string, r resolver) {
		add(name, r, args{arg: goodAddress}, tried(arg, kindAddress))
	}
	hash := func(name, arg string, r resolver) {
		add(name, r, args{arg: goodHash}, tried(arg, kindHash))
	}
	byDirection := func(name string, r resolver) {
		add(name, r, args{"address": goodAddress, "isFrom": true}, tried("address", kindAddress, "isFrom", kindFlag))
	}
	byLog := func(name string, r resolver) {
		add(name, r, args{"transactionHash": goodHash, "logIndex": 0}, tried("transactionHash", kindHash, "logIndex", kindFlag))
	}
	blockRange := func(name string, r resolver) {
		add(name, r, args{"fromBlock": "1", "toBlock": "9"}, tried("fromBlock", kindNumber, "toBlock", kindNumber))
	}
	timeRange := func(name string, r resolver) {
		add(name, r, args{"fromTime": "1", "toTime": "9"}, tried("fromTime", kindNumber, "toTime", kindNumber))
	}
	text := func(name, arg string, r resolver) {
		add(name, r, args{arg: "x"}, tried(arg, kindText))
	}

	// resolvers.go
	add("block", func(s *Schema) graphql.FieldResolveFn { return s.resolveBlock }, args{"number": "1"}, tried("number", kindNumber))
	hash("blockByHash", "hash", func(s *Schema) graphql.FieldResolveFn { return s.resolveBlockByHash })
	add("blocksRange", func(s *Schema) graphql.FieldResolveFn { return s.resolveBlocksRange }, args{"startNumber": "7", "endNumber": "7"}, tried("startNumber", kindNumber, "endNumber", kindNumber))
	hash("transaction", "hash", func(s *Schema) graphql.FieldResolveFn { return s.resolveTransaction })
	address("transactionsByAddress", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveTransactionsByAddress })
	hash("receipt", "transactionHash", func(s *Schema) graphql.FieldResolveFn { return s.resolveReceipt })
	add("receiptsByBlock", func(s *Schema) graphql.FieldResolveFn { return s.resolveReceiptsByBlock }, args{"blockNumber": "1"}, tried("blockNumber", kindNumber))
	add("blockFilter", parsed(func(p graphql.ResolveParams) (any, error) { return parseBlockFilter(p), nil }), args{"filter": args{}},
		tried("filter.numberFrom", kindNumber, "filter.numberTo", kindNumber, "filter.timestampFrom", kindNumber, "filter.timestampTo", kindNumber, "filter.miner", kindAddress))
	add("transactionFilter", parsed(func(p graphql.ResolveParams) (any, error) { return parseTransactionFilter(p), nil }), args{"filter": args{}},
		tried("filter.blockNumberFrom", kindNumber, "filter.blockNumberTo", kindNumber, "filter.from", kindAddress, "filter.to", kindAddress))
	logs := func(p graphql.ResolveParams) (any, error) {
		f, err := parseLogFilter(p)
		return f, err
	}
	add("logFilter", parsed(logs), args{"filter": args{}},
		tried("filter", kindFlag, "filter.address", kindAddress, "filter.blockNumberFrom", kindNumber, "filter.blockNumberTo", kindNumber))
	add("logFilterTopic", parsed(func(p graphql.ResolveParams) (any, error) {
		f, err := parseLogFilter(graphql.ResolveParams{Args: args{"filter": args{"topics": []any{p.Args["topic"]}}}})
		return f, err
	}), args{}, tried("topic", kindHash))
	add("blocksNumberRange", func(s *Schema) graphql.FieldResolveFn { return s.resolveBlocks }, args{"filter": args{"numberFrom": "1", "numberTo": "9"}},
		tried("filter.numberFrom", kindNumber))
	add("logsBlockRange", func(s *Schema) graphql.FieldResolveFn { return s.resolveLogs }, args{"filter": args{"blockNumberFrom": "9", "blockNumberTo": "9"}},
		tried("filter.blockNumberFrom", kindNumber))

	// resolvers_address.go
	address("contractCreation", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveContractCreation })
	address("addressOverview", "address", func(s *Schema) graphql.FieldResolveFn { return everyOverviewField(s.resolveAddressOverview) })
	address("contractsByCreator", "creator", func(s *Schema) graphql.FieldResolveFn { return s.resolveContractsByCreator })
	hash("internalTransactions", "transactionHash", func(s *Schema) graphql.FieldResolveFn { return s.resolveInternalTransactions })
	hash("internalTransactionsCollected", "transactionHash", func(s *Schema) graphql.FieldResolveFn { return s.resolveInternalTransactionsCollected })
	byDirection("internalTransactionsByAddress", func(s *Schema) graphql.FieldResolveFn { return s.resolveInternalTransactionsByAddress })
	byLog("erc20Transfer", func(s *Schema) graphql.FieldResolveFn { return s.resolveERC20Transfer })
	address("erc20TransfersByToken", "token", func(s *Schema) graphql.FieldResolveFn { return s.resolveERC20TransfersByToken })
	byDirection("erc20TransfersByAddress", func(s *Schema) graphql.FieldResolveFn { return s.resolveERC20TransfersByAddress })
	byLog("erc721Transfer", func(s *Schema) graphql.FieldResolveFn { return s.resolveERC721Transfer })
	address("erc721TransfersByToken", "token", func(s *Schema) graphql.FieldResolveFn { return s.resolveERC721TransfersByToken })
	byDirection("erc721TransfersByAddress", func(s *Schema) graphql.FieldResolveFn { return s.resolveERC721TransfersByAddress })
	add("erc721Owner", func(s *Schema) graphql.FieldResolveFn { return s.resolveERC721Owner }, args{"token": goodAddress, "tokenId": "1"}, tried("token", kindAddress, "tokenId", kindNumber))
	address("nftsByOwner", "owner", func(s *Schema) graphql.FieldResolveFn { return s.resolveNFTsByOwner })

	// resolvers_dynamic_contract.go
	address("registeredContract", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveRegisteredContract })
	address("unregisterContract", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveUnregisterContract })
	add("dynamicContractEvents", func(s *Schema) graphql.FieldResolveFn { return s.resolveDynamicContractEvents }, args{"filter": args{"fromBlock": "1", "toBlock": "9"}},
		tried("filter.contract", kindAddress, "filter.fromBlock", kindNumber, "filter.toBlock", kindNumber))
	add("registerContract", func(s *Schema) graphql.FieldResolveFn { return s.resolveRegisterContract }, args{"input": args{"address": goodAddress, "name": "n", "abi": "not json", "blockNumber": "1"}},
		tried("input", kindFlag, "input.address", kindAddress, "input.blockNumber", kindNumber))

	// resolvers_historical.go
	timeRange("blocksByTimeRange", func(s *Schema) graphql.FieldResolveFn { return s.resolveBlocksByTimeRange })
	add("blockByTimestamp", func(s *Schema) graphql.FieldResolveFn { return s.resolveBlockByTimestamp }, args{"timestamp": "1"}, tried("timestamp", kindNumber))
	add("transactionsByAddressFiltered", func(s *Schema) graphql.FieldResolveFn { return s.resolveTransactionsByAddressFiltered },
		args{"address": goodAddress, "filter": args{"fromBlock": "1", "toBlock": "9"}},
		tried("address", kindAddress, "filter", kindFlag, "filter.fromBlock", kindNumber, "filter.toBlock", kindNumber, "filter.fromTime", kindNumber,
			"filter.toTime", kindNumber, "filter.minValue", kindNumber, "filter.maxValue", kindNumber, "filter.minGasUsed", kindNumber, "filter.maxGasUsed", kindNumber))
	add("addressBalance", func(s *Schema) graphql.FieldResolveFn { return s.resolveAddressBalance }, args{"address": goodAddress}, tried("address", kindAddress, "blockNumber", kindNumber))
	add("balanceHistory", func(s *Schema) graphql.FieldResolveFn { return s.resolveBalanceHistory }, args{"address": goodAddress, "fromBlock": "1", "toBlock": "9"},
		tried("address", kindAddress, "fromBlock", kindNumber, "toBlock", kindNumber))
	add("topMiners", func(s *Schema) graphql.FieldResolveFn { return s.resolveTopMiners }, args{}, tried("fromBlock", kindNumber, "toBlock", kindNumber))
	address("tokenBalances", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveTokenBalances })
	blockRange("gasStats", func(s *Schema) graphql.FieldResolveFn { return s.resolveGasStats })
	add("addressGasStats", func(s *Schema) graphql.FieldResolveFn { return s.resolveAddressGasStats }, args{"address": goodAddress, "fromBlock": "1", "toBlock": "9"},
		tried("address", kindAddress, "fromBlock", kindNumber, "toBlock", kindNumber))
	blockRange("topAddressesByGasUsed", func(s *Schema) graphql.FieldResolveFn { return s.resolveTopAddressesByGasUsed })
	blockRange("topAddressesByTxCount", func(s *Schema) graphql.FieldResolveFn { return s.resolveTopAddressesByTxCount })
	timeRange("networkMetrics", func(s *Schema) graphql.FieldResolveFn { return s.resolveNetworkMetrics })
	address("addressStats", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveAddressStats })

	// resolvers_module.go
	address("accountModules", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveAccountModules })
	add("installedModules", func(s *Schema) graphql.FieldResolveFn { return s.resolveInstalledModules }, args{}, tried("account", kindAddress))
	address("moduleStats", "module", func(s *Schema) graphql.FieldResolveFn { return s.resolveModuleStats })

	// resolvers_reorg.go
	add("reorg", func(s *Schema) graphql.FieldResolveFn { return s.resolveReorg }, args{"id": "1"}, tried("id", kindNumber))
	add("orphanedBlocks", func(s *Schema) graphql.FieldResolveFn { return s.resolveOrphanedBlocks }, args{"number": "1"}, tried("number", kindNumber))
	hash("orphanedBlock", "hash", func(s *Schema) graphql.FieldResolveFn { return s.resolveOrphanedBlock })
	hash("orphanedTransaction", "hash", func(s *Schema) graphql.FieldResolveFn { return s.resolveOrphanedTransaction })

	// resolvers_rpcproxy.go
	add("contractCall", func(s *Schema) graphql.FieldResolveFn { return s.resolveContractCall },
		args{"address": goodAddress, "method": "f", "abi": `[{"name":"f","type":"function","inputs":[],"outputs":[],"stateMutability":"view"}]`},
		tried("address", kindAddress, "method", kindText))
	hash("transactionStatus", "txHash", func(s *Schema) graphql.FieldResolveFn { return s.resolveTransactionStatus })
	hash("internalTransactionsRPC", "txHash", func(s *Schema) graphql.FieldResolveFn { return s.resolveInternalTransactionsRPC })
	add("liveBalance", func(s *Schema) graphql.FieldResolveFn { return s.resolveLiveBalance }, args{"address": goodAddress}, tried("address", kindAddress, "blockNumber", kindNumber))

	// resolvers_setcode.go
	add("setCodeAuthorization", func(s *Schema) graphql.FieldResolveFn { return s.resolveSetCodeAuthorization }, args{"txHash": goodHash, "authIndex": 0}, tried("txHash", kindHash, "authIndex", kindFlag))
	hash("setCodeAuthorizationsByTx", "txHash", func(s *Schema) graphql.FieldResolveFn { return s.resolveSetCodeAuthorizationsByTx })
	address("setCodeAuthorizationsByTarget", "target", func(s *Schema) graphql.FieldResolveFn { return s.resolveSetCodeAuthorizationsByTarget })
	address("setCodeAuthorizationsByAuthority", "authority", func(s *Schema) graphql.FieldResolveFn { return s.resolveSetCodeAuthorizationsByAuthority })
	address("addressSetCodeInfo", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveAddressSetCodeInfo })
	add("setCodeTransactionsInBlock", func(s *Schema) graphql.FieldResolveFn { return s.resolveSetCodeTransactionsInBlock }, args{"blockNumber": "1"}, tried("blockNumber", kindNumber))

	// resolvers_token.go
	address("tokenMetadata", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveTokenMetadata })
	address("tokenHolders", "token", func(s *Schema) graphql.FieldResolveFn { return s.resolveTokenHolders })
	address("tokenHolderCount", "token", func(s *Schema) graphql.FieldResolveFn { return s.resolveTokenHolderCount })
	add("tokenBalance", func(s *Schema) graphql.FieldResolveFn { return s.resolveTokenBalance }, args{"token": goodAddress, "holder": goodAddress}, tried("token", kindAddress, "holder", kindAddress))
	address("tokenHolderStats", "token", func(s *Schema) graphql.FieldResolveFn { return s.resolveTokenHolderStats })

	// resolvers_userop.go
	hash("userOperation", "hash", func(s *Schema) graphql.FieldResolveFn { return s.resolveUserOperation })
	add("userOperations", func(s *Schema) graphql.FieldResolveFn { return s.resolveUserOperations }, args{}, tried("sender", kindAddress))
	address("userOperationsByAddress", "sender", func(s *Schema) graphql.FieldResolveFn { return s.resolveUserOperationsByAddress })
	address("bundler", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveBundler })
	address("factory", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveFactory })
	address("paymaster", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolvePaymaster })
	address("smartAccount", "address", func(s *Schema) graphql.FieldResolveFn { return s.resolveSmartAccount })

	// resolvers_notification.go and notification_expressions.go
	text("notificationSetting", "id", func(s *Schema) graphql.FieldResolveFn { return s.resolveNotificationSetting })
	text("notification", "id", func(s *Schema) graphql.FieldResolveFn { return s.resolveNotification })
	text("notificationStats", "settingId", func(s *Schema) graphql.FieldResolveFn { return s.resolveNotificationStats })
	text("deliveryHistory", "notificationId", func(s *Schema) graphql.FieldResolveFn { return s.resolveDeliveryHistory })
	text("deleteNotificationSetting", "id", func(s *Schema) graphql.FieldResolveFn { return s.resolveDeleteNotificationSetting })
	text("testNotificationSetting", "id", func(s *Schema) graphql.FieldResolveFn { return s.resolveTestNotificationSetting })
	text("retryNotification", "id", func(s *Schema) graphql.FieldResolveFn { return s.resolveRetryNotification })
	text("cancelNotification", "id", func(s *Schema) graphql.FieldResolveFn { return s.resolveCancelNotification })
	add("createNotificationSetting", func(s *Schema) graphql.FieldResolveFn { return s.resolveCreateNotificationSetting }, args{"input": args{"filter": args{}}},
		tried("input", kindFlag, "input.filter.addresses", kindAddress, "input.filter.minValue", kindNumber))
	add("updateNotificationSetting", func(s *Schema) graphql.FieldResolveFn { return s.resolveUpdateNotificationSetting }, args{"id": "x", "input": args{}},
		tried("id", kindText, "input", kindFlag))
	add("checkNotificationExpressions", func(s *Schema) graphql.FieldResolveFn { return s.resolveCheckNotificationExpressions }, args{"input": args{"block": args{}}},
		tried("input.block.number", kindNumber, "input.block.time", kindNumber))
	return cases
}

// with returns a copy of valid with the argument at path set to value, or
// removed when value is nil.
func with(valid args, path string, value any) args {
	out := args{}
	for k, v := range valid {
		out[k] = v
	}
	head, rest, nested := strings.Cut(path, ".")
	switch {
	case nested:
		inner, _ := out[head].(args)
		out[head] = with(inner, rest, value)
	case value == nil:
		delete(out, head)
	default:
		// The list arguments of the notification filter take the value as
		// their only entry.
		if head == "addresses" {
			value = []any{value}
		}
		out[head] = value
	}
	return out
}

type argumentRun struct {
	storage *argumentRecorder
	schema  *Schema
}

func newArgumentRun(t *testing.T, node string) argumentRun {
	t.Helper()
	store := &argumentRecorder{}
	logger := zap.NewNop()
	rpcClient, err := rpc.Dial(node)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rpcClient.Close)
	registrations := events.NewContractRegistrationService(events.NewDynamicEventParser(events.NewEventBus(1, 1)), nil)
	if _, err := registrations.RegisterContract(context.Background(), events.RegisterContractInput{Address: goodAddress, Name: "n", ABI: "[]"}); err != nil {
		t.Fatal(err)
	}
	proxy := rpcproxy.NewProxy(ethclient.NewClient(rpcClient), rpcClient, store, nil, logger)
	t.Cleanup(func() { _ = proxy.Stop() })
	return argumentRun{store, &Schema{
		storage:                     store,
		logger:                      logger,
		rpcProxy:                    proxy,
		contractRegistrationService: registrations,
		notificationService:         &recordingService{&argumentNotifications{argumentRecorder: store}},
	}}
}

// recordingService answers the expression check as well.
type recordingService struct{ *argumentNotifications }

func (r *recordingService) CheckExpressions(c notifications.ExpressionCheck) (*notifications.ExpressionCheckResult, error) {
	r.argumentRecorder.record("CheckExpressions", c)
	return nil, errRecorded
}

// eachArgument runs every input of every argument.
func eachArgument(t *testing.T, visit func(c argumentCase, path string, input any, calls []string, result any, err error)) {
	t.Helper()
	var nodeCalls []string
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(body, &request)
		nodeCalls = append(nodeCalls, "node:"+request.Method+string(request.Params))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"recorded"}}`, request.ID)
	}))
	defer node.Close()

	for _, c := range argumentCases() {
		for _, a := range c.tried {
			for _, input := range a.kind.inputs() {
				if a.kind == kindFlag && input != nil {
					continue
				}
				run := newArgumentRun(t, node.URL)
				nodeCalls = nil
				result, err := c.resolve(run.schema)(graphql.ResolveParams{Context: context.Background(), Args: with(c.valid, a.path, input)})
				visit(c, a.path, input, append(run.storage.calls, nodeCalls...), result, err)
			}
		}
	}
}

func TestArgumentBehaviour(t *testing.T) {
	var b strings.Builder
	eachArgument(t, func(c argumentCase, path string, input any, calls []string, result any, err error) {
		shown := "(missing)"
		if input != nil {
			shown = fmt.Sprintf("%#v", input)
		}
		message := ""
		if err != nil {
			message = " error: " + err.Error()
		} else if result == nil {
			message = " answers nothing"
		}
		line := fmt.Sprintf("%s %s=%s -> %s%s", c.name, path, shown, strings.Join(calls, " "), message)
		if strings.HasSuffix(line, " ") {
			line += "$" // shows the end of a line that ends with a space
		}
		b.WriteString(line + "\n")
	})
	recorded := sampleDigits.Replace(b.String())
	if *updateArgumentBehaviour {
		if err := os.WriteFile(argumentBehaviourFile, []byte(recorded), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(argumentBehaviourFile)
	if err != nil {
		t.Fatal(err)
	}
	got, expected := strings.Split(recorded, "\n"), strings.Split(string(want), "\n")
	if len(got) != len(expected) {
		t.Fatalf("%d lines, want %d", len(got), len(expected))
	}
	for i := range got {
		if got[i] != expected[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, got[i], expected[i])
		}
	}
}

// everyOverviewField runs resolve and then reads every value of the overview,
// as a query selecting all of its fields does. The order is the one the
// recorded store calls have.
func everyOverviewField(resolve graphql.FieldResolveFn) graphql.FieldResolveFn {
	return func(p graphql.ResolveParams) (interface{}, error) {
		result, err := resolve(p)
		overview, ok := result.(map[string]interface{})
		if err != nil || !ok {
			return result, err
		}
		for _, name := range []string{
			"balance", "isContract", "contractInfo", "internalTxCount", "erc20TokenCount", "erc721TokenCount",
			"transactionCount", "firstSeen", "lastSeen", "verificationInfo", "currentBalance", "nonce",
			"tokenMetadata", "hasDelegation", "asAuthorityCount",
		} {
			if value, ok := overview[name].(func() interface{}); ok {
				value()
			}
		}
		return result, nil
	}
}
