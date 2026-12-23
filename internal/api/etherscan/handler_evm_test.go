package etherscan

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const (
	evmTestSolcVersion = "0.8.20"
	evmTestCode        = "6001"
	// evmTestSolc records its input and answers with one contract whose
	// runtime code is evmTestCode.
	evmTestSolc = `#!/bin/sh
cat > "$(dirname "$0")/stdin"
echo '{"contracts":{"contract.sol":{"Foo":{"abi":[],"evm":{"deployedBytecode":{"object":"6001"}}}}}}'
`
	// evmTestSolcImmutable reports the second byte of the code as an immutable.
	evmTestSolcImmutable = `#!/bin/sh
cat > "$(dirname "$0")/stdin"
echo '{"contracts":{"contract.sol":{"Foo":{"abi":[],"evm":{"deployedBytecode":{"object":"6000","immutableReferences":{"1":[{"start":1,"length":1}]}}}}}}}'
`
)

// newCompilingHandler wires the handler to the real verifier and compiler, with
// a shell script for solc and a loopback node that serves evmTestCode. It
// returns the file solc's input is written to.
func newCompilingHandler(t *testing.T, stor *mockStorage) (*Handler, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for solc is not supported on windows")
	}
	binDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "solc-"+evmTestSolcVersion), []byte(evmTestSolc), 0o755))
	solc, err := compiler.NewSolcCompiler(&compiler.Config{BinDir: binDir, MaxCompilationTime: 10})
	require.NoError(t, err)

	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":"0x%s"}`, req.ID, evmTestCode)
	}))
	t.Cleanup(node.Close)
	client, err := ethclient.Dial(node.URL)
	require.NoError(t, err)
	t.Cleanup(client.Close)

	v, err := verifier.NewContractVerifier(verifier.DefaultConfig(solc, client))
	require.NoError(t, err)
	h := NewHandler(stor, v, zap.NewNop())
	t.Cleanup(h.Close)
	return h, filepath.Join(binDir, "stdin")
}

// verifyAndWait submits source with the given evmversion form value and
// returns the finished job's status response.
func verifyAndWait(t *testing.T, h *Handler, source, evmVersion string) Response {
	t.Helper()
	form := url.Values{}
	form.Set("contractaddress", jobsTestAddress)
	form.Set("sourceCode", source)
	form.Set("compilerversion", "v"+evmTestSolcVersion)
	form.Set("evmversion", evmVersion)
	req := httptest.NewRequest(http.MethodPost, "/api?module=contract&action=verifysourcecode", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	guid, ok := parseResponse(t, rec).Result.(string)
	require.True(t, ok)

	var resp Response
	require.Eventually(t, func() bool {
		resp = parseResponse(t, checkStatus(h, guid))
		return resp.Message != "Pending in queue"
	}, jobsTestWait, time.Millisecond)
	return resp
}

func TestVerifySourceCodePassesEVMVersionToCompiler(t *testing.T) {
	tests := []struct {
		name string
		form string
		want string // empty: the input has no evmVersion
	}{
		{"absent", "", ""},
		{"default", "default", ""},
		{"exact", "paris", "paris"},
		{"other case and spaces", " TANGERINEWHISTLE ", "tangerineWhistle"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stor := newMockStorage()
			h, stdin := newCompilingHandler(t, stor)

			resp := verifyAndWait(t, h, "contract Foo {}", tt.form)

			require.Equal(t, "Pass - Verified", resp.Message, resp.Result)
			data, err := os.ReadFile(stdin)
			require.NoError(t, err)
			var input struct {
				Settings map[string]any `json:"settings"`
			}
			require.NoError(t, json.Unmarshal(data, &input))
			if tt.want == "" {
				assert.NotContains(t, input.Settings, "evmVersion")
			} else {
				assert.Equal(t, tt.want, input.Settings["evmVersion"])
			}
			stored := stor.verifications[common.HexToAddress(jobsTestAddress)]
			require.NotNil(t, stored)
			// The stand-in reports no metadata: no source hash, and the
			// version is the requested one.
			assert.Equal(t, port.MatchGradePartial, stored.MatchGrade)
			assert.Equal(t, tt.want, stored.EVMVersion)
		})
	}
}

func TestVerifySourceCodeUnknownEVMVersion(t *testing.T) {
	h, stdin := newCompilingHandler(t, newMockStorage())

	resp := verifyAndWait(t, h, "contract Foo {}", "bogus")

	assert.Equal(t, "Fail - Unable to verify", resp.Message)
	assert.Contains(t, resp.Result, "invalid evm version")
	assert.NoFileExists(t, stdin, "solc does not run")
}

func TestVerifySourceCodeStandardJsonIgnoresFormEVMVersion(t *testing.T) {
	const input = `{"language":"Solidity","sources":{"a.sol":{"content":"contract Foo {}"}},"settings":{"evmVersion":"london"}}`
	stor := newMockStorage()
	h, stdin := newCompilingHandler(t, stor)

	resp := verifyAndWait(t, h, input, "bogus")

	require.Equal(t, "Pass - Verified", resp.Message, resp.Result)
	data, err := os.ReadFile(stdin)
	require.NoError(t, err)
	assert.Equal(t, input, string(data))
	stored := stor.verifications[common.HexToAddress(jobsTestAddress)]
	require.NotNil(t, stored)
	assert.Equal(t, "london", stored.EVMVersion, "the version of the input's settings was used")
}

// verifysourcecode stores the immutable values of the deployed code.
func TestVerifySourceCodeRecordsImmutables(t *testing.T) {
	stor := newMockStorage()
	h, stdin := newCompilingHandler(t, stor)
	solc := filepath.Join(filepath.Dir(stdin), "solc-"+evmTestSolcVersion)
	require.NoError(t, os.WriteFile(solc, []byte(evmTestSolcImmutable), 0o755))

	resp := verifyAndWait(t, h, "contract Foo {}", "")

	require.Equal(t, "Pass - Verified", resp.Message, resp.Result)
	record, err := stor.GetContractVerification(context.Background(), common.HexToAddress(jobsTestAddress))
	require.NoError(t, err)
	assert.Equal(t, []port.ImmutableValue{
		{ID: "1", Value: "0x01", Positions: []port.ImmutablePosition{{Start: 1, Length: 1}}},
	}, record.Immutables)
}
