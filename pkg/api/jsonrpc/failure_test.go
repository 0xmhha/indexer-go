package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	abiDecoder "github.com/0xmhha/indexer-go/internal/abi"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// snapshotFailure is a store whose read snapshot and call reads fail.
type snapshotFailure struct {
	port.QueryStore
	err error
}

func (s snapshotFailure) ListABIs(context.Context) ([]common.Address, error) { return nil, nil }

func (s snapshotFailure) ReadSnapshot(context.Context, func(context.Context) error) error {
	return s.err
}

type callsFailure struct {
	port.QueryStore
	err error
}

func (s callsFailure) ListABIs(context.Context) ([]common.Address, error) { return nil, nil }

func (s callsFailure) ExecutionCallRange(context.Context, port.ExecutionCallRangeQuery) (port.ExecutionCallRangePage, error) {
	return port.ExecutionCallRangePage{}, s.err
}

func serveFailure(t *testing.T, store port.QueryStore, body io.Reader) (string, string) {
	t.Helper()
	core, logs := observer.New(zap.ErrorLevel)
	server := NewServer(store, zap.New(core))
	t.Cleanup(server.Close)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/rpc", body))
	var text strings.Builder
	for _, e := range logs.All() {
		fmt.Fprintln(&text, e.Message, e.ContextMap())
	}
	return response.Body.String(), text.String()
}

func TestFailuresOutsideMethodsAnswerFixedMessage(t *testing.T) {
	cause := &port.StoreError{Cause: errors.New("placeholder-host refused")}
	request := func(method, params string) io.Reader {
		return strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params))
	}

	answer, logged := serveFailure(t, snapshotFailure{err: cause}, request("getLatestHeight", `{}`))
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32050,"message":"query snapshot unavailable","data":{"retryable":false,"reason":"internal error"}}}`, answer)
	assert.Equal(t, 1, strings.Count(logged, "placeholder-host"), logged)

	answer, _ = serveFailure(t, snapshotFailure{err: port.ErrExecutionRewinding}, request("getLatestHeight", `{}`))
	assert.JSONEq(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"error":{"code":-32050,"message":"query snapshot unavailable","data":{"retryable":true,"reason":%q}}}`, port.ErrExecutionRewinding), answer)

	answer, logged = serveFailure(t, callsFailure{err: cause}, request("getExecutionCalls",
		`{"address":"0x1111111111111111111111111111111111111111","fromBlock":"1","toBlock":"2"}`))
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"error":{"code":-32050,"message":"execution_calls_unavailable","data":{"code":"execution_calls_unavailable"}}}`, answer)
	assert.Equal(t, 1, strings.Count(logged, "placeholder-host"), logged)

	answer, logged = serveFailure(t, callsFailure{}, iotest.ErrReader(&net.OpError{Op: "read", Err: errors.New("placeholder-host reset")}))
	assert.Contains(t, answer, `"message":"request body too large or unreadable","data":"internal error"`)
	assert.Contains(t, logged, "placeholder-host")

	answer, _ = serveFailure(t, callsFailure{}, strings.NewReader(strings.Repeat(" ", 3<<20)))
	assert.Contains(t, answer, `"data":"http: request body too large"`)
}

func TestInternalFailureLog(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	logger := zap.New(core)
	ctx := context.WithValue(context.Background(), methodKey{}, "someMethod")
	for _, c := range []struct {
		err   error
		level zapcore.Level
		data  string
	}{
		{&port.StoreError{Cause: errors.New("placeholder")}, zap.ErrorLevel, "internal error"},
		{errors.New("undecodable value"), zap.ErrorLevel, "undecodable value"},
		{fmt.Errorf("read: %w", context.DeadlineExceeded), zap.ErrorLevel, "read: context deadline exceeded"},
		{context.Canceled, zap.DebugLevel, "context canceled"},
		{port.ErrNotFound, zap.DebugLevel, "not found"},
		{port.ErrExecutionRewinding, zap.DebugLevel, port.ErrExecutionRewinding.Error()},
		{inputError{errors.New("bad input")}, zap.DebugLevel, "bad input"},
	} {
		got := InternalFailure(ctx, logger, "failed", c.err, zap.String("field", "value"))
		assert.Equal(t, NewError(InternalError, "failed", c.data), got)
		entries := logs.TakeAll()
		require.Len(t, entries, 1, c.data)
		assert.Equal(t, c.level, entries[0].Level, c.data)
		assert.Equal(t, "someMethod", entries[0].ContextMap()["method"])
		assert.Equal(t, "value", entries[0].ContextMap()["field"])
	}
}

func TestNotificationRefusalsAreLoggedForDebugging(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	for _, c := range []struct {
		err   error
		level zapcore.Level
		data  string
	}{
		{errors.New("setting name is required"), zap.DebugLevel, "setting name is required"},
		{&port.StoreError{Cause: errors.New("placeholder")}, zap.ErrorLevel, "internal error"},
		{context.DeadlineExceeded, zap.ErrorLevel, "context deadline exceeded"},
	} {
		got := notificationFailure(context.Background(), zap.New(core), "failed", c.err)
		assert.Equal(t, NewError(InternalError, "failed", c.data), got)
		entries := logs.TakeAll()
		require.Len(t, entries, 1, c.data)
		assert.Equal(t, c.level, entries[0].Level, c.data)
	}
}

// TestInputRefusalsAreLoggedForDebugging serves requests that only their own
// parameters make fail, at sites that also report failures of the server.
func TestInputRefusalsAreLoggedForDebugging(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	server := NewServer(callsFailure{}, zap.New(core))
	t.Cleanup(server.Close)
	server.handler.abiDecoder = abiDecoder.NewDecoder()
	require.NoError(t, server.handler.abiDecoder.LoadABI(common.Address{1}, "", `[]`))
	for method, params := range map[string]string{
		"eth_getLogs": `[{"fromBlock":"nothing"}]`,
		"decodeLog":   `[{"address":"0x0100000000000000000000000000000000000000","topics":[],"data":"0x"}]`,
	} {
		logs.TakeAll()
		_, rpcErr := server.HandleMethodDirect(context.Background(), method, json.RawMessage(params))
		require.NotNil(t, rpcErr, method)
		assert.NotEqual(t, "internal error", rpcErr.Data, method)
		entries := logs.TakeAll()
		require.Len(t, entries, 1, method)
		assert.Equal(t, zap.DebugLevel, entries[0].Level, method)
		assert.Equal(t, method, entries[0].ContextMap()["method"])
	}
}

// sourceFindings returns where file could put an error's text into an answer.
// It goes by the shapes the answering packages use, without type checking:
//   - Error() is called only for the two codes about what the caller sent,
//     which keep the text of the parser that refused it;
//   - a formatting call takes no value named like an error, except to build a
//     panic;
//   - the message and data of any other error answer have a known shape;
//   - an Error value is made by NewError.
func sourceFindings(file *ast.File) (found []token.Pos, answers int) {
	report := func(n ast.Node) { found = append(found, n.Pos()) }
	allowed := map[ast.Node]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			// NewError builds the value; its own literal is the one allowed.
			return x.Name.Name != "NewError"
		case *ast.CompositeLit:
			if identName(x.Type) == "Error" {
				report(x)
			}
		case *ast.CallExpr:
			switch name := identName(x.Fun); {
			case name == "panic":
				return false
			case name == "Error" && len(x.Args) == 0 && !allowed[x]:
				report(x)
			case isFormatting(x):
				for _, a := range x.Args {
					if n := identName(a); n == "err" || n == "cause" || strings.HasSuffix(n, "Err") {
						report(a)
					}
				}
			case (name == "InternalFailure" || name == "notificationFailure") && len(x.Args) >= 4:
				answers++
				if !knownShape(x.Args[2]) {
					report(x.Args[2])
				}
			case name == "NewError" && len(x.Args) == 3:
				answers++
				switch code := identName(x.Args[0]); code {
				case "InvalidParams", "ParseError":
					for _, a := range x.Args[1:] {
						ast.Inspect(a, func(n ast.Node) bool {
							allowed[n] = true
							return true
						})
					}
				default:
					if !knownShape(x.Args[1]) {
						report(x.Args[1])
					}
					data := x.Args[2]
					if code == "InternalError" && identName(data) != "nil" || !knownData(data) {
						report(data)
					}
				}
			}
		}
		return true
	})
	return found, answers
}

func isFormatting(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && identName(sel.X) == "fmt" && sel.Sel.Name != "Errorf"
}

// knownShape reports whether e is text the server wrote: literals, the values
// today's messages are built from, and their concatenation or formatting.
func knownShape(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return slices.Contains([]string{"message", "msg", "what", "scope", "filterID", "method",
			"maxLogsBlockRange", "maxLogsRows"}, x.Name)
	case *ast.SelectorExpr:
		return identName(x.X) == "e" && x.Sel.Name == "Code"
	case *ast.BinaryExpr:
		return knownShape(x.X) && knownShape(x.Y)
	case *ast.CallExpr:
		switch identName(x.Fun) {
		case "Hex", "MaxFiltersPerClient":
			return true
		case "string", "Sprintf":
			return !slices.ContainsFunc(x.Args, func(a ast.Expr) bool { return !knownShape(a) })
		}
	}
	return false
}

// knownData reports whether e is a data member the code answers today.
func knownData(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == "nil"
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		return ok && (identName(sel.X) == "publicerror" && sel.Sel.Name == "Text" || sel.Sel.Name == "Extensions")
	case *ast.CompositeLit:
		for _, element := range x.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				return false
			}
			call, ok := pair.Value.(*ast.CallExpr)
			if !ok || identName(call.Fun) != "Is" && identName(call.Fun) != "Text" {
				return false
			}
		}
		return true
	}
	return false
}

// identName is the last name of an identifier or selector, "" otherwise.
func identName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

// TestServerCausesAreNotWrittenToClients reads the sources of the packages
// that answer JSON-RPC and Etherscan requests.
func TestServerCausesAreNotWrittenToClients(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "../../../x/*/*/api/*.go", "../../../x/*/api/*.go", "../../../internal/api/etherscan/*.go"} {
		found, err := filepath.Glob(pattern)
		require.NoError(t, err)
		files = append(files, found...)
	}
	require.Greater(t, len(files), 20)
	fset := token.NewFileSet()
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, err)
		found, answers := sourceFindings(file)
		checked += answers
		for _, pos := range found {
			t.Errorf("%s: an error's text could reach the client", fset.Position(pos))
		}
	}
	assert.Greater(t, checked, 200, "answers checked")
}

func TestSourceCheckFindsErrorTexts(t *testing.T) {
	for name, body := range map[string]string{
		"text kept in a variable":  `text := err.Error(); return NewError(InternalError, "m", text)`,
		"text as a later message":  `text := err.Error(); return NewError(LimitExceeded, text, nil)`,
		"error value as data":      `return NewError(LimitExceeded, "m", err)`,
		"error under another name": `return NewError(LimitExceeded, fmt.Sprintf("m: %v", failed), nil)`,
		"literal":                  `return &Error{Code: InternalError, Data: err}`,
		"result member":            `return map[string]any{"reason": err.Error()}`,
		"through a helper":         `return describe(fmt.Sprint(err))`,
		"error value in data map":  `return NewError(-32050, "m", map[string]any{"reason": err})`,
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "probe.go", "package p\nfunc f() any {"+body+"}", 0)
		require.NoError(t, err, name)
		found, _ := sourceFindings(file)
		assert.NotEmpty(t, found, name)
	}
}
