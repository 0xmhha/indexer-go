package verifier

import (
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/internal/compiler"
)

// The code of a library knows the library's own address, to tell a direct call
// from a delegate call. The compiler cannot know it and leaves zeros, which
// deployment replaces: solc's legacy code generation at the start of the code
// (PUSH20 <address> ADDRESS EQ), its IR code generation at an immutable
// reference of a fixed name.
const (
	libraryPrefix    = "73"
	librarySuffix    = "3014"
	libraryAddressID = "library_deploy_address"
)

var zeroAddress = strings.Repeat("0", common.AddressLength*hexCharsPerByte)

// memoryInits is how legacy generated code starts, after the address check in
// a library: it sets the free memory pointer. solc before 0.4.22 set 0x60.
var memoryInits = []string{"6080604052", "6060604052"}

// legacySolidity reports whether solc's legacy code generation made the
// compilation from Solidity. Yul has no metadata.
func legacySolidity(metadata string) bool {
	var m struct {
		Language string `json:"language"`
		Settings struct {
			ViaIR bool `json:"viaIR"`
		} `json:"settings"`
	}
	return json.Unmarshal([]byte(metadata), &m) == nil && m.Language == "Solidity" && !m.Settings.ViaIR
}

// withLibraryAddress returns the compiled code, without 0x, as deployment at
// address leaves it: with the address of a library filled in. It is returned
// unchanged when it is no library or the deployed code does not hold address
// there, so that any other address stays a difference.
//
// Yul and IR generated code can start with the same comparison without being a
// library. The zeros are the source's own there and must not be filled.
func withLibraryAddress(compiled *compiler.CompilationResult, deployed string, address common.Address) string {
	code := strings.TrimPrefix(compiled.Bytecode, "0x")
	body, found := strings.CutPrefix(code, libraryPrefix+zeroAddress+librarySuffix)
	if !found || !legacySolidity(compiled.Metadata) ||
		!slices.ContainsFunc(memoryInits, func(init string) bool { return strings.HasPrefix(body, init) }) {
		return code
	}
	filled := libraryPrefix + hex.EncodeToString(address[:]) + librarySuffix
	if !strings.HasPrefix(deployed, filled) {
		return code
	}
	return filled + body
}

// libraryAddressAgrees reports whether the address that IR generated library
// code holds is address, or zero in code that was not deployed by a
// transaction (a genesis account). It is true for code without one.
func libraryAddressAgrees(deployed string, refs map[string][]compiler.ImmutableReference, address common.Address) bool {
	want := hex.EncodeToString(common.LeftPadBytes(address[:], common.HashLength))
	for _, ref := range refs[libraryAddressID] {
		if ref.Length != common.HashLength {
			return false
		}
		if value := immutableValue(deployed, ref); value != want && strings.Trim(value, "0") != "" {
			return false
		}
	}
	return true
}

// compareAt compares the code deployed at address with a compilation. Beyond
// CompareBytecodeWithImmutables it knows the address a library must hold.
func (v *ContractVerifier) compareAt(address common.Address, deployed string, compiled *compiler.CompilationResult) (Comparison, error) {
	deployed = strings.TrimPrefix(deployed, "0x")
	linked := *compiled
	linked.Bytecode = withLibraryAddress(compiled, deployed, address)
	comparison, err := v.CompareBytecodeWithImmutables(deployed, &linked)
	// Identical code has nothing filled in, and its references are unchecked.
	if err != nil || !comparison.Match || deployed == linked.Bytecode {
		return comparison, err
	}
	if !libraryAddressAgrees(deployed, compiled.ImmutableReferences, address) {
		return Comparison{Reason: "library code holds another address than its own"}, nil
	}
	return comparison, nil
}
