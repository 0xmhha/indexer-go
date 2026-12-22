package verifier

import (
	"context"
	"fmt"
	"testing"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// solcTail returns the real metadata tail of the release build named name.
func solcTail(t *testing.T, name string) string {
	t.Helper()
	for _, tt := range solcTails {
		if tt.name == name {
			return tt.tail
		}
	}
	t.Fatalf("no solc tail %q", name)
	return ""
}

// TestVerifyRefusesOtherDeployedMetadata pins that the compiler version and the
// experimental flag of the deployed metadata have to be those of the
// compilation, and that appended metadata has to be there at all.
func TestVerifyRefusesOtherDeployedMetadata(t *testing.T) {
	tests := []struct {
		name               string
		deployed, compiled string
		reason             string
	}{
		{"other compiler version", solcTail(t, "0.8.20"), solcTail(t, "0.8.30"), "compiler version"},
		{"no compiler version deployed", solcTail(t, "0.4.26"), solcTail(t, "0.5.17"), "compiler version"},
		{"other experimental flag", solcTail(t, "0.5.17"), solcTail(t, "0.5.17 experimental"), "experimental"},
		{"no metadata deployed", "", solcTail(t, "0.8.30"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &ContractVerifier{config: &Config{
				Compiler: &mockCompiler{compileResult: &compiler.CompilationResult{
					Bytecode: deployedCode + tt.compiled, MetadataAppended: true,
				}},
				EthClient: codeClient(t, deployedCode+tt.deployed),
			}}

			result, err := v.Verify(context.Background(), &VerificationRequest{})

			require.ErrorIs(t, err, ErrBytecodeMismatch)
			assert.False(t, result.Success)
			assert.ErrorContains(t, err, tt.reason)
		})
	}
}

// metadataTail appends the 2-byte length to a metadata map built by hand, for
// forms no release writes.
func metadataTail(blob string) string {
	return blob + fmt.Sprintf("%04x", len(blob)/hexCharsPerByte)
}

func TestCompareBytecodeWithImmutablesGrades(t *testing.T) {
	const (
		exact    = port.MatchGradeExact
		partial  = port.MatchGradePartial
		mismatch = port.MatchGrade("")
		version  = "compiler version differs from the deployed metadata"
		flag     = "experimental flag differs from the deployed metadata"
	)
	hash := entry("ipfs", cborBytes(34))
	text := func(s string) string { return metadataTail(cborMap(hash, entry("solc", cborText(s)))) }
	experimental := func(value string) string { return metadataTail(cborMap(hash, entry("experimental", value))) }
	// A hash that only the last byte of the value tells apart.
	release := solcTail(t, "0.8.30")
	otherHash := release[:20] + "00" + release[22:]
	// An ending that is not metadata, as a compiled code that cannot be read.
	const unreadable, otherUnreadable = "11110002", "22220002"

	tests := []struct {
		name               string
		appended           bool
		deployed, compiled string
		grade              port.MatchGrade // empty: refused
		reason             string
	}{
		{"same", true, release, release, exact, ""},
		{"same without solc entry", true, solcTail(t, "0.4.26"), solcTail(t, "0.4.26"), exact, ""},
		{"same experimental", true, solcTail(t, "0.5.17 experimental"), solcTail(t, "0.5.17 experimental"), exact, ""},
		{"same text version", true, text("0.8.30-nightly"), text("0.8.30-nightly"), exact, ""},
		{"same without hash", true, solcTail(t, "0.8.30 bytecodeHash none"), solcTail(t, "0.8.30 bytecodeHash none"), partial, ""},
		{"other hash", true, otherHash, release, partial, ""},
		{"other hash, via IR", true, solcTail(t, "0.8.30 viaIR"), release, partial, ""},
		{"other hash kind", true, solcTail(t, "0.8.30 bzzr1"), release, partial, ""},
		{"hash only deployed", true, release, solcTail(t, "0.8.30 bytecodeHash none"), partial, ""},
		{"hash only compiled", true, solcTail(t, "0.8.30 bytecodeHash none"), release, partial, ""},
		{"no metadata deployed", true, "", release, mismatch, ""},
		{"deployed ending not metadata", true, unreadable, release, mismatch, ""},
		{"other version", true, solcTail(t, "0.8.20"), release, mismatch, version},
		{"other text version", true, text("0.8.29-nightly"), text("0.8.30-nightly"), mismatch, version},
		{"text and release version", true, text("0.8.30"), release, mismatch, version},
		{"version only deployed", true, solcTail(t, "0.5.17"), solcTail(t, "0.4.26"), mismatch, version},
		{"version only compiled", true, solcTail(t, "0.4.26"), solcTail(t, "0.5.17"), mismatch, version},
		{"experimental only deployed", true, solcTail(t, "0.5.17 experimental"), solcTail(t, "0.5.17"), mismatch, flag},
		{"experimental only compiled", true, solcTail(t, "0.5.17"), solcTail(t, "0.5.17 experimental"), mismatch, flag},
		{"other experimental value", true, experimental("f4"), experimental("f5"), mismatch, flag},
		{"not appended", false, release, release, partial, ""},
		{"not appended, other ending", false, solcTail(t, "0.8.30 viaIR"), release, mismatch, ""},
		{"compiled ending unreadable", true, unreadable, unreadable, partial, ""},
		{"compiled ending unreadable, other ending", true, otherUnreadable, unreadable, mismatch, ""},
		{"compiled ending unreadable, metadata deployed", true, release, unreadable, mismatch, ""},
	}
	v := &ContractVerifier{config: &Config{}}
	for _, tt := range tests {
		// Each row without and with an immutable value that differs; the value
		// does not change the grade.
		codes := []struct {
			name               string
			deployed, compiled string
			refs               map[string][]compiler.ImmutableReference
		}{
			{"", compiledCode, compiledCode, nil},
			{", immutable", deployedCode, compiledCode, oneRef(2, 1)},
		}
		for _, code := range codes {
			t.Run(tt.name+code.name, func(t *testing.T) {
				got, err := v.CompareBytecodeWithImmutables("0x"+code.deployed+tt.deployed, &compiler.CompilationResult{
					Bytecode:            code.compiled + tt.compiled,
					ImmutableReferences: code.refs,
					MetadataAppended:    tt.appended,
				})

				require.NoError(t, err)
				assert.Equal(t, Comparison{Match: tt.grade != mismatch, Grade: tt.grade, Reason: tt.reason}, got)
			})
		}
	}
}

func TestVerifyReportsGradeAndEVMVersion(t *testing.T) {
	code := deployedCode + solcTail(t, "0.8.30")
	tests := []struct {
		name     string
		appended bool
		want     port.MatchGrade
	}{
		{"same source hash", true, port.MatchGradeExact},
		{"no appended metadata", false, port.MatchGradePartial},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &ContractVerifier{config: &Config{
				Compiler: &mockCompiler{compileResult: &compiler.CompilationResult{
					Bytecode: code, MetadataAppended: tt.appended, EVMVersion: "prague",
				}},
				EthClient: codeClient(t, code),
			}}

			result, err := v.Verify(context.Background(), &VerificationRequest{})

			require.NoError(t, err)
			assert.Equal(t, tt.want, result.MatchGrade)
			assert.Equal(t, "prague", result.EVMVersion)
		})
	}
}
