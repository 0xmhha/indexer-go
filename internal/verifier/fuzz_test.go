package verifier

import (
	"encoding/binary"
	"encoding/hex"
	"math"
	"strings"
	"testing"
)

func FuzzValidSolcMetadata(f *testing.F) {
	for _, tt := range solcTails {
		blob, err := hex.DecodeString(tt.tail[:len(tt.tail)-4])
		if err != nil {
			f.Fatal(err)
		}
		f.Add(blob)
	}
	f.Add([]byte{})
	f.Add([]byte{0xa1})
	f.Add([]byte{0xa1, 0x64, 's', 'o', 'l', 'c', 0x58})
	f.Add([]byte{0xbf, 0x7f, 0xff})

	f.Fuzz(func(t *testing.T, b []byte) {
		if _, ok := parseSolcMetadata(b); ok && int(b[0]-cborMapBase) > cborMapMaxEntries {
			t.Fatalf("accepted too many entries: %x", b)
		}
	})
}

func FuzzStripMetadata(f *testing.F) {
	for _, tt := range solcTails {
		f.Add("6080" + tt.tail)
	}
	f.Add("")
	f.Add("ffff")
	f.Add("zzzz0002")

	v := &ContractVerifier{config: &Config{}}
	f.Fuzz(func(t *testing.T, code string) {
		got := v.stripMetadata(code)
		if !strings.HasPrefix(code, got) {
			t.Fatalf("result %q is not a prefix of %q", got, code)
		}
		if got == code {
			return
		}
		// Only one whole metadata map and its length field may be removed.
		removed, err := hex.DecodeString(code[len(got):])
		if err != nil || len(removed) < metadataLengthBytes {
			t.Fatalf("removed %q (%v)", code[len(got):], err)
		}
		blob, length := removed[:len(removed)-metadataLengthBytes], removed[len(removed)-metadataLengthBytes:]
		if _, ok := parseSolcMetadata(blob); !ok || int(binary.BigEndian.Uint16(length)) != len(blob) {
			t.Fatalf("removed %x, which is not metadata", removed)
		}
	})
}

func FuzzImmutableReferences(f *testing.F) {
	f.Add(deployedCode, compiledCode, 2, 1)
	f.Add(deployedCode+"0", compiledCode, -1, 0)
	f.Add("0x", "00", math.MaxInt, math.MaxInt)
	f.Add("00", "11", math.MinInt, math.MinInt)
	f.Add(deployedCode+solcTails[0].tail, compiledCode, 5, 1)

	v := &ContractVerifier{config: &Config{}}
	f.Fuzz(func(t *testing.T, deployed, compiled string, start, length int) {
		refs := oneRef(start, length)
		// Any input gives a result or an error, never a panic.
		for _, metadataAppended := range []bool{true, false} {
			compilation := appended(compiled, refs)
			compilation.MetadataAppended = metadataAppended
			if got, err := v.CompareBytecodeWithImmutables(deployed, compilation); got.Match && err != nil {
				t.Fatalf("match with error: %v", err)
			}
		}
		masked, err := v.maskImmutablePositions(compiled, refs)
		if err != nil {
			return
		}
		from, to := start*hexCharsPerByte, (start+length)*hexCharsPerByte
		want := compiled[:from] + strings.Repeat(string(maskChar), to-from) + compiled[to:]
		if masked != want {
			t.Fatalf("masked %q, want %q", masked, want)
		}
	})
}
