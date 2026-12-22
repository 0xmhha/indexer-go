package verifier

import (
	"context"
	"math"
	"testing"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func oneRef(start, length int) map[string][]compiler.ImmutableReference {
	return map[string][]compiler.ImmutableReference{"1": {{Start: start, Length: length}}}
}

// Two 5-byte codes that differ in byte 2.
const (
	deployedCode = "6080aa4052"
	compiledCode = "6080004052"
)

func TestCompareBytecodeWithImmutablesRejectsBadPositions(t *testing.T) {
	v := &ContractVerifier{config: &Config{}}
	mixed := map[string][]compiler.ImmutableReference{
		"1": {{Start: 2, Length: 1}},
		"2": {{Start: 4, Length: 2}},
	}

	tests := []struct {
		name string
		refs map[string][]compiler.ImmutableReference
	}{
		{"negative start", oneRef(-1, 1)},
		{"smallest start", oneRef(math.MinInt, 1)},
		{"zero length", oneRef(2, 0)},
		{"negative length", oneRef(2, -1)},
		{"smallest length", oneRef(2, math.MinInt)},
		{"start past the code", oneRef(100, 32)},
		{"start at the end", oneRef(5, 1)},
		{"end past the code", oneRef(3, 3)},
		{"end overflows", oneRef(math.MaxInt, math.MaxInt)},
		{"hex offset overflows", oneRef(math.MaxInt/2+1, 1)},
		{"huge length", oneRef(2, math.MaxInt)},
		{"one good and one bad", mixed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got Comparison
			var err error
			require.NotPanics(t, func() {
				got, err = v.CompareBytecodeWithImmutables(deployedCode, appended(compiledCode, tt.refs))
			})
			require.ErrorIs(t, err, ErrInvalidImmutableReference)
			assert.False(t, got.Match)
		})
	}
}

func TestCompareBytecodeWithImmutablesPositionLimits(t *testing.T) {
	v := &ContractVerifier{config: &Config{}}
	tail := solcTails[len(solcTails)-1].tail

	tests := []struct {
		name               string
		deployed, compiled string
		refs               map[string][]compiler.ImmutableReference
		want               bool
		wantErr            error
	}{
		{"whole code", deployedCode, compiledCode, oneRef(0, 5), true, nil},
		{"last byte", "60806040aa", "6080604000", oneRef(4, 1), true, nil},
		// The position is inside the code, not inside the metadata.
		{"inside the metadata", deployedCode + tail, compiledCode + tail, oneRef(5, 1), false, ErrInvalidImmutableReference},
		// Different lengths are a mismatch, even when a position does not fit
		// the shorter code.
		{"deployed shorter", "6080", compiledCode, oneRef(2, 1), false, nil},
		{"deployed longer", compiledCode + "00", compiledCode, oneRef(2, 1), false, nil},
		{"different length and bad position", "6080", compiledCode, oneRef(-1, 1), false, nil},
		{"deployed odd", deployedCode + "0", compiledCode, oneRef(2, 1), false, nil},
		{"both odd", deployedCode + "0", compiledCode + "0", oneRef(2, 1), false, nil},
		{"both odd and bad position", deployedCode + "0", compiledCode + "0", oneRef(-1, 1), false, nil},
		{"both odd and identical", deployedCode + "0", deployedCode + "0", oneRef(2, 1), true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got Comparison
			var err error
			require.NotPanics(t, func() {
				got, err = v.CompareBytecodeWithImmutables(tt.deployed, appended(tt.compiled, tt.refs))
			})
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got.Match)
		})
	}
}

// solc writes one value to every position of an immutable variable, so code
// whose positions disagree did not come from the source.
func TestCompareBytecodeWithImmutablesValuesAgree(t *testing.T) {
	v := &ContractVerifier{config: &Config{}}
	const compiled = "600000600000600000610000610000620000"
	refs := map[string][]compiler.ImmutableReference{
		"1": {{Start: 1, Length: 2}, {Start: 4, Length: 2}, {Start: 7, Length: 2}},
		"2": {{Start: 10, Length: 2}, {Start: 13, Length: 2}},
		"3": {{Start: 16, Length: 2}},
	}
	first, second := solcTails[len(solcTails)-1].tail, solcTails[len(solcTails)-2].tail

	tests := []struct {
		name     string
		deployed string
		want     bool
	}{
		{"same value at every position", "60aabb60aabb60aabb61ccdd61ccdd62eeff", true},
		{"one value for every variable", "60aabb60aabb60aabb61aabb61aabb62aabb", true},
		{"unset", compiled, true},
		{"first position differs", "60aabc60aabb60aabb61ccdd61ccdd62eeff", false},
		{"middle position differs", "60aabb60aabc60aabb61ccdd61ccdd62eeff", false},
		{"last position differs", "60aabb60aabb60aabc61ccdd61ccdd62eeff", false},
		{"first byte differs", "60aabb60abbb60aabb61ccdd61ccdd62eeff", false},
		{"one position unset", "60aabb60000060aabb61ccdd61ccdd62eeff", false},
		{"other variable differs", "60aabb60aabb60aabb61ccdd61ccde62eeff", false},
		{"other code", "61aabb60aabb60aabb61ccdd61ccdd62eeff", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := v.CompareBytecodeWithImmutables(tt.deployed, &compiler.CompilationResult{
				Bytecode: compiled, ImmutableReferences: refs,
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Match)

			got, err = v.CompareBytecodeWithImmutables(tt.deployed+first, appended(compiled+second, refs))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Match, "with metadata")
		})
	}
}

// A refusal for this reason says so and carries no grade.
func TestCompareBytecodeWithImmutablesReason(t *testing.T) {
	v := &ContractVerifier{config: &Config{}}
	got, err := v.CompareBytecodeWithImmutables("aabb", &compiler.CompilationResult{
		Bytecode:            "0000",
		ImmutableReferences: map[string][]compiler.ImmutableReference{"7": {{Start: 0, Length: 1}, {Start: 1, Length: 1}}},
	})
	require.NoError(t, err)
	assert.Equal(t, Comparison{Reason: "immutable variable has different values in the deployed code"}, got)
}

type codeService struct{ code hexutil.Bytes }

func (s codeService) GetCode(common.Address, string) hexutil.Bytes { return s.code }

// TestVerifyIgnoresMetadataVarianceSetting pins that allow_metadata_variance
// only changes CompareBytecode: Verify always ignores appended metadata.
func TestVerifyIgnoresMetadataVarianceSetting(t *testing.T) {
	first, second := solcTails[len(solcTails)-1].tail, solcTails[len(solcTails)-2].tail
	require.NotEqual(t, first, second)

	server := rpc.NewServer()
	t.Cleanup(server.Stop)
	require.NoError(t, server.RegisterName("eth", codeService{code: common.FromHex(deployedCode + first)}))
	client := ethclient.NewClient(rpc.DialInProc(server))
	t.Cleanup(client.Close)

	tests := []struct {
		name     string
		compiled string
		refs     map[string][]compiler.ImmutableReference
		wantErr  error
	}{
		{"other metadata", deployedCode + second, nil, nil},
		{"immutable and other metadata", compiledCode + second, oneRef(2, 1), nil},
		{"other code", compiledCode + first, nil, ErrBytecodeMismatch},
		{"bad position", compiledCode + first, oneRef(5, 1), ErrInvalidImmutableReference},
	}
	for _, allowVariance := range []bool{true, false} {
		for _, tt := range tests {
			v := &ContractVerifier{config: &Config{
				Compiler: &mockCompiler{compileResult: &compiler.CompilationResult{
					Bytecode:            tt.compiled,
					ImmutableReferences: tt.refs,
					MetadataAppended:    true,
				}},
				EthClient:             client,
				AllowMetadataVariance: allowVariance,
			}}

			result, err := v.Verify(context.Background(), &VerificationRequest{})

			require.ErrorIs(t, err, tt.wantErr, "%s (variance=%v)", tt.name, allowVariance)
			assert.Equal(t, tt.wantErr == nil, result.Success, "%s (variance=%v)", tt.name, allowVariance)
		}
	}
}

func TestMaskImmutablePositions_ReportsSameReference(t *testing.T) {
	v := &ContractVerifier{config: &Config{}}
	refs := map[string][]compiler.ImmutableReference{}
	for _, id := range []string{"1", "2", "3", "4", "5", "6"} {
		refs[id] = []compiler.ImmutableReference{{Start: -1, Length: 1}}
	}
	// Map order changes between calls; the reported reference must not.
	for range 32 {
		_, err := v.maskImmutablePositions("6080", refs)
		require.ErrorContains(t, err, `id "1"`)
	}
}
