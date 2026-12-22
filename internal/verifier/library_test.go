package verifier

import (
	"context"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	libraryHex      = "00000000000000000000000000000000000a11ce"
	otherLibraryHex = "00000000000000000000000000000000000b0b00"
	// The beginnings solc 0.8.30 gives a library.
	legacyLibraryRest = "301460806040525f5ffd"
	irLibraryStart    = "6080604052307f"

	legacyMetadata = `{"compiler":{"version":"0.8.30"},"language":"Solidity","settings":{"optimizer":{"enabled":true}}}`
	irMetadata     = `{"compiler":{"version":"0.8.30"},"language":"Solidity","settings":{"viaIR":true}}`
)

func legacyLibrary(address string) string { return "73" + address + legacyLibraryRest }

func irLibrary(address string) string {
	return irLibraryStart + strings.Repeat("0", 24) + address + "1415"
}

func TestVerifyLibraryAddress(t *testing.T) {
	first, second := solcTail(t, "0.8.30"), solcTail(t, "0.8.30 viaIR")
	irRefs := map[string][]compiler.ImmutableReference{
		libraryAddressID: {{Start: len(irLibraryStart) / 2, Length: common.HashLength}},
	}
	shortRef := map[string][]compiler.ImmutableReference{
		libraryAddressID: {{Start: len(irLibraryStart)/2 + 12, Length: common.AddressLength}},
	}
	const exact, partial, mismatch = port.MatchGradeExact, port.MatchGradePartial, port.MatchGrade("")
	tests := []struct {
		name               string
		deployed, compiled string
		refs               map[string][]compiler.ImmutableReference
		notAppended        bool
		want               port.MatchGrade
	}{
		{"legacy, own address", legacyLibrary(libraryHex) + first, legacyLibrary(zeroAddress) + first, nil, false, exact},
		{"legacy, own address, other source hash", legacyLibrary(libraryHex) + second, legacyLibrary(zeroAddress) + first, nil, false, partial},
		{"legacy, own address, no metadata", legacyLibrary(libraryHex), legacyLibrary(zeroAddress), nil, true, partial},
		{"legacy, zero address", legacyLibrary(zeroAddress) + first, legacyLibrary(zeroAddress) + first, nil, false, exact},
		{"legacy, other address", legacyLibrary(otherLibraryHex) + first, legacyLibrary(zeroAddress) + first, nil, false, mismatch},
		{"legacy, own address, other code", legacyLibrary(libraryHex) + "00" + first, legacyLibrary(zeroAddress) + "01" + first, nil, false, mismatch},
		{"legacy, source with an address", legacyLibrary(libraryHex) + first, legacyLibrary(otherLibraryHex) + first, nil, false, mismatch},
		{"address not compared with ADDRESS", "73" + libraryHex + "50" + first, "73" + zeroAddress + "50" + first, nil, false, mismatch},
		{"address later in the code", "00" + legacyLibrary(libraryHex) + first, "00" + legacyLibrary(zeroAddress) + first, nil, false, mismatch},
		{"shorter than a library", "73" + libraryHex, "73" + zeroAddress, nil, true, mismatch},
		{"IR, own address", irLibrary(libraryHex) + first, irLibrary(zeroAddress) + first, irRefs, false, exact},
		{"IR, zero address", irLibrary(zeroAddress) + second, irLibrary(zeroAddress) + first, irRefs, false, partial},
		{"IR, other address", irLibrary(otherLibraryHex) + first, irLibrary(zeroAddress) + first, irRefs, false, mismatch},
		{"IR, reference of another length", irLibrary(libraryHex) + first, irLibrary(zeroAddress) + first, shortRef, false, mismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled := &compiler.CompilationResult{
				Bytecode: "0x" + tt.compiled, ImmutableReferences: tt.refs,
				MetadataAppended: !tt.notAppended, Metadata: legacyMetadata,
			}
			v := &ContractVerifier{config: &Config{
				Compiler:  &mockCompiler{compileResult: compiled},
				EthClient: codeClient(t, tt.deployed),
			}}

			result, err := v.Verify(context.Background(), &VerificationRequest{Address: common.HexToAddress(libraryHex)})

			assert.Equal(t, tt.want, result.MatchGrade)
			assert.Equal(t, tt.want != mismatch, result.Success)
			assert.Equal(t, "0x"+tt.compiled, compiled.Bytecode, "the compilation is not changed")
			if tt.want == mismatch {
				require.ErrorIs(t, err, ErrBytecodeMismatch)
				return
			}
			require.NoError(t, err)
		})
	}
}

// Code that only looks like a library: the compiler's zeros are the source's
// own, so another value in the deployed code is other code.
func TestVerifyFillsAddressOnlyInLibraries(t *testing.T) {
	const old = "301460606040526004"
	const noMemoryInit = "3014600057"
	tests := []struct {
		name, rest, metadata string
		want                 bool
	}{
		{"library", legacyLibraryRest, legacyMetadata, true},
		{"library of an old compiler", old, legacyMetadata, true},
		{"Yul", legacyLibraryRest, "", false},
		{"Yul with metadata", legacyLibraryRest, `{"language":"Yul","settings":{}}`, false},
		{"via IR", legacyLibraryRest, irMetadata, false},
		{"unreadable metadata", legacyLibraryRest, "{", false},
		{"no memory initialization", noMemoryInit, legacyMetadata, false},
		{"memory initialization later", noMemoryInit + "6080604052", legacyMetadata, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &ContractVerifier{config: &Config{}}
			got, err := v.compareAt(common.HexToAddress(libraryHex), "0x73"+libraryHex+tt.rest,
				&compiler.CompilationResult{Bytecode: "0x73" + zeroAddress + tt.rest, Metadata: tt.metadata})

			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Match)
		})
	}
}
