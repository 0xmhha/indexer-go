package verifier

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// recordedImmutables is what solc 0.8.30 reported for the contract of
// testdata/immutables-0.8.30.input.json.
func recordedImmutables(t *testing.T) *compiler.CompilationResult {
	t.Helper()
	data, err := os.ReadFile("testdata/immutables-0.8.30.output.json")
	require.NoError(t, err)
	var out struct {
		Contracts map[string]map[string]struct {
			Metadata string `json:"metadata"`
			Evm      struct {
				DeployedBytecode struct {
					Object              string                                   `json:"object"`
					ImmutableReferences map[string][]compiler.ImmutableReference `json:"immutableReferences"`
				} `json:"deployedBytecode"`
			} `json:"evm"`
		} `json:"contracts"`
	}
	require.NoError(t, json.Unmarshal(data, &out))
	contract := out.Contracts["contract.sol"]["Vault"]
	return &compiler.CompilationResult{
		Bytecode:            contract.Evm.DeployedBytecode.Object,
		Metadata:            contract.Metadata,
		MetadataAppended:    true,
		ImmutableReferences: contract.Evm.DeployedBytecode.ImmutableReferences,
	}
}

// deploy writes each value at every position of its id, as deployment does.
func deploy(t *testing.T, compiled *compiler.CompilationResult, values map[string]string) string {
	t.Helper()
	code := []byte(compiled.Bytecode)
	for id, value := range values {
		for _, ref := range compiled.ImmutableReferences[id] {
			require.Len(t, value, ref.Length*hexCharsPerByte)
			copy(code[ref.Start*hexCharsPerByte:], value)
		}
	}
	return string(code)
}

// verifyCode runs Verify against a node that serves code.
func verifyCode(t *testing.T, compiled *compiler.CompilationResult, code string) *VerificationResult {
	t.Helper()
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":"0x%s"}`, req.ID, code)
	}))
	t.Cleanup(node.Close)
	client, err := ethclient.Dial(node.URL)
	require.NoError(t, err)
	t.Cleanup(client.Close)
	v, err := NewContractVerifier(DefaultConfig(&mockCompiler{compileResult: compiled}, client))
	require.NoError(t, err)
	result, err := v.Verify(context.Background(), &VerificationRequest{})
	require.NoError(t, err)
	return result
}

func TestVerifyReportsImmutableValues(t *testing.T) {
	compiled := recordedImmutables(t)
	var (
		capValue = strings.Repeat("0", 62) + "64"
		owner    = strings.Repeat("0", 24) + strings.Repeat("ab", common.AddressLength)
		tag      = "deadbeef" + strings.Repeat("0", 56)
	)
	code := deploy(t, compiled, map[string]string{"3": capValue, "5": owner, "7": tag})

	result := verifyCode(t, compiled, code)

	assert.Equal(t, []port.ImmutableValue{
		{ID: "3", Value: "0x" + capValue, Positions: []port.ImmutablePosition{{Start: 72, Length: 32}, {Start: 297, Length: 32}}},
		{ID: "5", Value: "0x" + owner, Positions: []port.ImmutablePosition{{Start: 181, Length: 32}, {Start: 252, Length: 32}}},
		{ID: "7", Value: "0x" + tag, Positions: []port.ImmutablePosition{{Start: 333, Length: 32}}},
	}, result.Immutables)
}

// Values that are all zero leave the deployed code equal to the compiled code.
func TestVerifyReportsZeroImmutableValues(t *testing.T) {
	compiled := recordedImmutables(t)
	result := verifyCode(t, compiled, compiled.Bytecode)
	require.Len(t, result.Immutables, 3)
	assert.Equal(t, "0x"+strings.Repeat("0", 64), result.Immutables[0].Value)
}

// An empty set of references says the contract has no immutables. Output
// without the set (not selected, or a compiler that has none) says nothing.
func TestVerifyReportsNoImmutables(t *testing.T) {
	none := map[string][]compiler.ImmutableReference{}
	result := verifyCode(t, &compiler.CompilationResult{Bytecode: "6001", ImmutableReferences: none}, "6001")
	assert.NotNil(t, result.Immutables)
	assert.Empty(t, result.Immutables)
}

func TestVerifyWithoutReferencesRecordsNothing(t *testing.T) {
	result := verifyCode(t, &compiler.CompilationResult{Bytecode: "6001"}, "6001")
	assert.Nil(t, result.Immutables)
}

func TestImmutableValuesLimits(t *testing.T) {
	code := strings.Repeat("00", 4*maxImmutablePositions)
	// refs makes n variables with perVariable positions of length bytes each.
	refs := func(n, perVariable, length int) map[string][]compiler.ImmutableReference {
		out := map[string][]compiler.ImmutableReference{}
		for i := range n {
			for j := range perVariable {
				out[strconv.Itoa(i)] = append(out[strconv.Itoa(i)], compiler.ImmutableReference{Start: i*perVariable + j, Length: length})
			}
		}
		return out
	}
	one := func(id string, start, length int) map[string][]compiler.ImmutableReference {
		return map[string][]compiler.ImmutableReference{id: {{Start: start, Length: length}}}
	}
	tests := []struct {
		name string
		refs map[string][]compiler.ImmutableReference
		want int // -1: not recorded
	}{
		{"most variables", refs(maxImmutables, 1, 1), maxImmutables},
		{"too many variables", refs(maxImmutables+1, 1, 1), -1},
		{"most positions", refs(1, maxImmutablePositions, 1), 1},
		{"too many positions", refs(1, maxImmutablePositions+1, 1), -1},
		{"value too long", one("1", 0, common.HashLength+1), -1},
		{"longest id", one(strings.Repeat("1", maxImmutableIDLength), 0, 1), 1},
		{"id too long", one(strings.Repeat("1", maxImmutableIDLength+1), 0, 1), -1},
		{"negative start", one("1", -1, 1), -1},
		{"outside the code", one("1", len(code), 1), -1},
		{"empty position", one("1", 0, 0), -1},
		{"no position", map[string][]compiler.ImmutableReference{"1": {}}, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := immutableValues(code, tt.refs)
			if tt.want < 0 {
				assert.Nil(t, got)
				return
			}
			assert.Len(t, got, tt.want)
		})
	}
}

// Positions and variables come out by first position, whatever order the
// compiler listed them in. There are enough variables, with ids that run
// against the positions, for map order not to give the result by chance.
func TestImmutableValuesOrder(t *testing.T) {
	const variables = 40
	var (
		code strings.Builder
		want []port.ImmutableValue
	)
	refs := map[string][]compiler.ImmutableReference{}
	for i := range variables {
		id := strconv.Itoa(2*variables - i)
		fmt.Fprintf(&code, "%02x", i)
		// Listed last position first; both hold the same byte.
		refs[id] = []compiler.ImmutableReference{{Start: variables + i, Length: 1}, {Start: i, Length: 1}}
		want = append(want, port.ImmutableValue{
			ID:        id,
			Value:     fmt.Sprintf("0x%02x", i),
			Positions: []port.ImmutablePosition{{Start: i, Length: 1}, {Start: variables + i, Length: 1}},
		})
	}

	assert.Equal(t, want, immutableValues(code.String()+code.String(), refs))
}

// Variables that start at one position come out by id.
func TestImmutableValuesOrderOfEqualPositions(t *testing.T) {
	const variables = 40
	refs := map[string][]compiler.ImmutableReference{}
	var want []string
	for i := range variables {
		id := fmt.Sprintf("%02d", i)
		refs[id] = []compiler.ImmutableReference{{Start: 0, Length: 1}}
		want = append(want, id)
	}

	var got []string
	for _, value := range immutableValues("aa", refs) {
		got = append(got, value.ID)
	}

	assert.Equal(t, want, got)
}

// The comparison refuses such code first; identical code is not compared at
// its positions, so the values are checked here too.
func TestImmutableValuesDiffering(t *testing.T) {
	got := immutableValues("aabb", map[string][]compiler.ImmutableReference{
		"1": {{Start: 0, Length: 1}, {Start: 1, Length: 1}},
	})
	assert.Nil(t, got)
}
