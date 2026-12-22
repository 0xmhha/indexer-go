package compiler

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stdJSONWith is a standard json input with the given outputSelection.
func stdJSONWith(selection string) string {
	return `{"language":"Solidity","sources":{"a.sol":{"content":"contract A {}"}},` +
		`"settings":{"outputSelection":` + selection + `}}`
}

func TestCompileSelectsMetadataOfStandardJson(t *testing.T) {
	tests := []struct {
		name      string
		selection string
		want      string
	}{
		{"absent from the list", `{"*":{"*":["abi","evm.deployedBytecode"]}}`,
			`{"*":{"*":["abi","evm.deployedBytecode","metadata"]}}`},
		{"several files and contracts", `{"a.sol":{"A":["evm"],"B":["abi","metadata"]},"b.sol":{"*":["abi"]}}`,
			`{"a.sol":{"A":["evm","metadata"],"B":["abi","metadata"]},"b.sol":{"*":["abi","metadata"]}}`},
		{"file level list", `{"*":{"":["ast"],"*":["abi"]}}`,
			`{"*":{"":["ast"],"*":["abi","metadata"]}}`},
		// A contract with an empty list is not compiled; it stays that way.
		{"empty list", `{"a.sol":{"A":["abi"],"B":[]}}`, `{"a.sol":{"A":["abi","metadata"],"B":[]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			solc := newStandInSolc(t, oneContractOutput, "", 0)
			_, err := solc.compile(CompilationOptions{SourceCode: stdJSONWith(tt.selection)})
			require.NoError(t, err)
			got, ran := solc.input(t)
			require.True(t, ran)
			assert.JSONEq(t, stdJSONWith(tt.want), got)
		})
	}
}

// An input there is nothing to add to, or one that cannot be read, reaches
// solc byte for byte.
func TestCompileKeepsStandardJsonInput(t *testing.T) {
	const head = `{ "language" : "Solidity",  "sources" : { "a.sol" : { "content" : "// <a & b> é" } }`
	tests := map[string]string{
		"listed":                  head + `, "settings": {"outputSelection": {"*": {"*": ["abi", "metadata"]}}}}`,
		"every output":            head + `, "settings": {"outputSelection": {"*": {"*": ["*"]}}}}`,
		"file level only":         head + `, "settings": {"outputSelection": {"*": {"": ["ast"]}}}}`,
		"null list":               head + `, "settings": {"outputSelection": {"*": {"*": null}}}}`,
		"no selection":            head + `, "settings": {"optimizer": {"enabled": true}}}`,
		"no settings":             head + `}`,
		"null settings":           head + `, "settings": null}`,
		"selection not an object": head + `, "settings": {"outputSelection": ["abi"]}}`,
		"list not an array":       head + `, "settings": {"outputSelection": {"*": {"A": ["abi"], "B": "abi"}}}}`,
		"not json":                head + `, "settings": `,
	}
	for name, source := range tests {
		t.Run(name, func(t *testing.T) {
			solc := newStandInSolc(t, oneContractOutput, "", 0)
			_, err := solc.compile(CompilationOptions{SourceCode: source})
			require.NoError(t, err)
			got, ran := solc.input(t)
			require.True(t, ran)
			assert.Equal(t, source, got)
		})
	}
}

// Adding to the selection leaves every other value as it was.
func TestCompileSelectingMetadataKeepsOtherValues(t *testing.T) {
	const rest = `"language":"Solidity","sources":{"a.sol":{"content":"// <a & b> é 한 \u003c \n"}},` +
		`"auxiliary":{"big":123456789012345678901234567890}`
	input := func(list string) string {
		return `{` + rest + `,"settings":{"remappings":["a=<b>&c"],"optimizer":{"runs":1.5e3},` +
			`"outputSelection":{"*":{"*":` + list + `}}}}`
	}
	solc := newStandInSolc(t, oneContractOutput, "", 0)

	_, err := solc.compile(CompilationOptions{SourceCode: input(`["abi"]`)})

	require.NoError(t, err)
	got, ran := solc.input(t)
	require.True(t, ran)
	assert.JSONEq(t, input(`["abi","metadata"]`), got)
	for _, kept := range []string{`<a & b> é 한`, `123456789012345678901234567890`, `a=<b>&c`, `1.5e3`} {
		assert.Contains(t, got, kept)
	}
}
