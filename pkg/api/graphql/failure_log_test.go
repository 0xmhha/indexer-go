package graphql

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// failingBlocks answers every block read with err.
type failingBlocks struct {
	*mockStorage
	err error
}

func (f *failingBlocks) GetBlock(context.Context, uint64) (*model.Block, error) { return nil, f.err }

func (f *failingBlocks) GetBlockByHash(context.Context, common.Hash) (*model.Block, error) {
	return nil, f.err
}

func (f *failingBlocks) GetBlocks(context.Context, uint64, uint64) ([]*model.Block, error) {
	return nil, f.err
}

// TestResolverFailureIsLoggedOnce: a failed read is one log entry, which
// keeps what the resolver knows about it, and the answer does not change.
func TestResolverFailureIsLoggedOnce(t *testing.T) {
	hash := common.HexToHash("0x01").Hex()
	for _, tt := range []struct {
		name, query string
		// failure and field are the resolver's message and one of its fields.
		failure, field string
	}{
		{"returned as it is", `{ block(number: "1") { number } }`, "failed to get block", "number"},
		{"by hash", `{ blockByHash(hash: "` + hash + `") { number } }`, "failed to get block by hash", "hash"},
		{"wrapped", `{ blocks(filter: {numberFrom: "1", numberTo: "2"}) { totalCount } }`, "failed to get blocks", "startBlock"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			store := &failingBlocks{mockStorage: &mockStorage{latestHeight: 5}, err: &port.StoreError{Cause: errors.New("disk broke")}}
			handler, err := NewHandler(store, zap.New(core))
			require.NoError(t, err)
			logs.TakeAll()

			result := handler.ExecuteQuery(tt.query, nil)

			require.Len(t, result.Errors, 1)
			assert.Equal(t, publicerror.Internal, result.Errors[0].Message)
			assert.Nil(t, result.Errors[0].Extensions)
			entries := logs.FilterLevelExact(zap.ErrorLevel).All()
			require.Len(t, entries, 1)
			fields := entries[0].ContextMap()
			assert.Equal(t, tt.failure, fields["failure"])
			assert.Contains(t, fields, tt.field)
			assert.Contains(t, fields["error"], "disk broke")
		})
	}
}

// TestResolverFailureTheClientReads: a failure the client reads is not logged
// by the handler, so the resolver's entry stays.
func TestResolverFailureTheClientReads(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	store := &failingBlocks{mockStorage: &mockStorage{latestHeight: 5}, err: port.ErrNotFound}
	handler, err := NewHandler(store, zap.New(core))
	require.NoError(t, err)
	logs.TakeAll()

	result := handler.ExecuteQuery(`{ block(number: "1") { number } }`, nil)

	require.Len(t, result.Errors, 1)
	assert.Equal(t, port.ErrNotFound.Error(), result.Errors[0].Message)
	entries := logs.FilterLevelExact(zap.ErrorLevel).All()
	require.Len(t, entries, 1)
	assert.Equal(t, "failed to get block", entries[0].Message)
}

// TestResolversDoNotLogWhatTheyReturn: no resolver logs an error and returns
// it in the same branch; it returns the error of resolveFailure, or of
// Extension.Failure, instead.
func TestResolversDoNotLogWhatTheyReturn(t *testing.T) {
	var files []string
	for _, pattern := range []string{
		"resolvers*.go",
		"../../../x/*/*/api/*.go",
		"../../../internal/features/*/api/*.go",
		"../../features/*/api/*.go",
	} {
		matched, err := filepath.Glob(pattern)
		require.NoError(t, err)
		require.NotEmpty(t, matched, pattern)
		for _, name := range matched {
			if !strings.HasSuffix(name, "_test.go") {
				files = append(files, name)
			}
		}
	}
	fset := token.NewFileSet()
	for _, name := range files {
		// The verification failures are fixed texts, which the handler does
		// not log, and are logged at their own levels.
		file, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(file, func(n ast.Node) bool {
			block, ok := n.(*ast.BlockStmt)
			if !ok {
				return true
			}
			logged := false
			for _, stmt := range block.List {
				if expr, ok := stmt.(*ast.ExprStmt); ok {
					logged = logged || isErrorLog(expr.X)
				}
				if ret, ok := stmt.(*ast.ReturnStmt); ok && logged {
					assert.False(t, returnsErr(ret), "%s logs and returns", fset.Position(ret.Pos()))
				}
			}
			return true
		})
	}
}

// isErrorLog reports whether x is a call of s.logger.Error.
func isErrorLog(x ast.Expr) bool {
	call, ok := x.(*ast.CallExpr)
	if !ok {
		return false
	}
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Error" {
		return false
	}
	logger, ok := method.X.(*ast.SelectorExpr)
	return ok && logger.Sel.Name == "logger"
}

// returnsErr reports whether ret names the variable err outside a call of
// resolveFailure or Extension.Failure, which an extension's resolvers keep as
// failure.
func returnsErr(ret *ast.ReturnStmt) bool {
	found := false
	for _, result := range ret.Results {
		ast.Inspect(result, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if method, ok := call.Fun.(*ast.SelectorExpr); ok && isFailureCall(method.Sel.Name) {
					return false
				}
			}
			if ident, ok := n.(*ast.Ident); ok && ident.Name == "err" {
				found = true
			}
			return true
		})
	}
	return found
}

func isFailureCall(name string) bool {
	return name == "resolveFailure" || name == "Failure" || name == "failure"
}
