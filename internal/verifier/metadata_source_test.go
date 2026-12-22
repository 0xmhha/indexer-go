package verifier

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// codeClient is a client of a node that has code at every address.
func codeClient(t *testing.T, code string) *ethclient.Client {
	t.Helper()
	server := rpc.NewServer()
	t.Cleanup(server.Stop)
	require.NoError(t, server.RegisterName("eth", codeService{code: common.FromHex(code)}))
	client := ethclient.NewClient(rpc.DialInProc(server))
	t.Cleanup(client.Close)
	return client
}

// TestVerifyFollowsCompilerMetadata runs Compile to Verify with a shell script
// in place of solc: whether the end of the code may differ follows the
// metadata the compiler reports.
func TestVerifyFollowsCompilerMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for solc is not supported on windows")
	}
	const version = "0.8.20"
	compiled := deployedCode + solcMetadata("aa")
	deployed := deployedCode + solcMetadata("bb")

	tests := []struct {
		name     string
		metadata string
		deployed string
		wantErr  error
	}{
		{"appended, other metadata", `{"settings":{"metadata":{"bytecodeHash":"ipfs"}}}`, deployed, nil},
		{"turned off, same code", `{"settings":{"metadata":{"appendCBOR":false}}}`, compiled, nil},
		{"turned off, other ending", `{"settings":{"metadata":{"appendCBOR":false}}}`, deployed, ErrBytecodeMismatch},
		{"no metadata, same code", "", compiled, nil},
		{"no metadata, other ending", "", deployed, ErrBytecodeMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := json.Marshal(map[string]any{"contracts": map[string]any{"contract.sol": map[string]any{
				"A": map[string]any{"metadata": tt.metadata,
					"evm": map[string]any{"deployedBytecode": map[string]any{"object": compiled}}},
			}}})
			require.NoError(t, err)
			dir := t.TempDir()
			out := filepath.Join(dir, "out.json")
			require.NoError(t, os.WriteFile(out, output, 0o600))
			script := "#!/bin/sh\ncat >/dev/null\ncat \"$(dirname \"$0\")/out.json\"\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "solc-"+version), []byte(script), 0o755))
			solc, err := compiler.NewSolcCompiler(&compiler.Config{BinDir: dir, MaxCompilationTime: 10})
			require.NoError(t, err)
			v := &ContractVerifier{config: &Config{Compiler: solc, EthClient: codeClient(t, tt.deployed)}}

			result, err := v.Verify(context.Background(), &VerificationRequest{
				SourceCode: "contract A {}", CompilerVersion: version,
			})

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantErr == nil, result.Success)
		})
	}
}

// appended is a compilation whose code ends with metadata where it looks so.
func appended(code string, refs map[string][]compiler.ImmutableReference) *compiler.CompilationResult {
	return &compiler.CompilationResult{Bytecode: code, ImmutableReferences: refs, MetadataAppended: true}
}

func TestCompareBytecodeWithImmutablesFollowsMetadataAppended(t *testing.T) {
	// The endings look like metadata in every case.
	first := deployedCode + solcMetadata("aa")
	second := deployedCode + solcMetadata("bb")
	// The second with another value at byte 2, where the reference points.
	otherFirst := compiledCode + solcMetadata("aa")
	otherSecond := compiledCode + solcMetadata("bb")
	// A reference to 2 bytes of the hash, inside the metadata-shaped ending.
	inEnding := oneRef(15, 2)
	otherEnding := first[:15*hexCharsPerByte] + "ffff" + first[17*hexCharsPerByte:]

	tests := []struct {
		name               string
		appended           bool
		deployed, compiled string
		refs               map[string][]compiler.ImmutableReference
		want               bool
		wantErr            error
	}{
		{"appended, other ending", true, first, second, nil, true, nil},
		{"appended, other ending and immutable", true, first, otherSecond, oneRef(2, 1), true, nil},
		{"not appended, same code", false, first, first, nil, true, nil},
		{"not appended, other ending", false, first, second, nil, false, nil},
		{"not appended, other immutable", false, first, otherFirst, oneRef(2, 1), true, nil},
		{"not appended, other immutable and ending", false, first, otherSecond, oneRef(2, 1), false, nil},
		{"not appended, immutable in the ending", false, otherEnding, first, inEnding, true, nil},
		{"appended, immutable in the ending", true, otherEnding, first, inEnding, false, ErrInvalidImmutableReference},
		{"not appended, position past the code", false, first, second, oneRef(len(first)/hexCharsPerByte, 1), false, ErrInvalidImmutableReference},
		{"not appended, other length", false, deployedCode, first, oneRef(2, 1), false, nil},
	}
	v := &ContractVerifier{config: &Config{}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := v.CompareBytecodeWithImmutables("0x"+tt.deployed, &compiler.CompilationResult{
				Bytecode: tt.compiled, ImmutableReferences: tt.refs, MetadataAppended: tt.appended,
			})

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got.Match)
		})
	}
}
