package verifier

import (
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cborText(s string) string {
	return hex.EncodeToString(append([]byte{0x60 + byte(len(s))}, s...))
}

// cborLongText is a text string whose length is in a byte of its own, a form
// solc does not write in the metadata map.
func cborLongText(n int) string {
	return hex.EncodeToString([]byte{0x78, byte(n)}) + strings.Repeat("76", n)
}

func cborBytes(n int) string {
	head := []byte{0x40 + byte(n)}
	if n > 23 {
		head = []byte{0x58, byte(n)}
	}
	return hex.EncodeToString(head) + strings.Repeat("ab", n)
}

func entry(key, value string) string { return cborText(key) + value }

func cborMap(entries ...string) string {
	return hex.EncodeToString([]byte{0xa0 + byte(len(entries))}) + strings.Join(entries, "")
}

func TestValidSolcMetadataValueRules(t *testing.T) {
	const cborTrueHex, cborFalseHex, cborOne = "f5", "f4", "01"
	ipfs := entry("ipfs", cborBytes(34))
	bzzr0 := entry("bzzr0", cborBytes(32))
	bzzr1 := entry("bzzr1", cborBytes(32))
	solc := entry("solc", cborBytes(3))
	experimental := entry("experimental", cborTrueHex)

	tests := []struct {
		name string
		blob string
		want bool
	}{
		{"ipfs", cborMap(ipfs), true},
		{"ipfs one short", cborMap(entry("ipfs", cborBytes(33))), false},
		{"ipfs one long", cborMap(entry("ipfs", cborBytes(35))), false},
		{"ipfs text", cborMap(entry("ipfs", cborText("hash"))), false},
		{"ipfs text of the hash length", cborMap(entry("ipfs", cborLongText(34))), false},
		{"ipfs bool", cborMap(entry("ipfs", cborTrueHex)), false},
		{"bzzr0", cborMap(bzzr0), true},
		{"bzzr0 one short", cborMap(entry("bzzr0", cborBytes(31))), false},
		{"bzzr0 one long", cborMap(entry("bzzr0", cborBytes(33))), false},
		{"bzzr0 text", cborMap(entry("bzzr0", cborText("hash"))), false},
		{"bzzr0 text of the hash length", cborMap(entry("bzzr0", cborLongText(32))), false},
		{"bzzr1", cborMap(bzzr1), true},
		{"bzzr1 one short", cborMap(entry("bzzr1", cborBytes(31))), false},
		{"bzzr1 one long", cborMap(entry("bzzr1", cborBytes(33))), false},
		{"bzzr1 bool", cborMap(entry("bzzr1", cborFalseHex)), false},
		{"solc", cborMap(solc), true},
		{"solc one short", cborMap(entry("solc", cborBytes(2))), false},
		{"solc one long", cborMap(entry("solc", cborBytes(4))), false},
		{"solc text", cborMap(entry("solc", cborText("0.8.30-nightly"))), true},
		{"solc text of 23", cborMap(entry("solc", cborText(strings.Repeat("v", 23)))), true},
		{"solc text of 24", cborMap(entry("solc", cborLongText(24))), false},
		{"solc text of 23 with a length byte", cborMap(entry("solc", cborLongText(23))), false},
		{"solc bool", cborMap(entry("solc", cborTrueHex)), false},
		{"solc integer", cborMap(entry("solc", cborOne)), false},
		{"experimental true", cborMap(experimental), true},
		{"experimental false", cborMap(entry("experimental", cborFalseHex)), true},
		{"experimental bytes", cborMap(entry("experimental", cborBytes(1))), false},
		{"experimental text", cborMap(entry("experimental", cborText("true"))), false},
		{"hash, experimental and solc", cborMap(bzzr1, experimental, solc), true},
		{"duplicate hash key", cborMap(ipfs, ipfs), false},
		{"duplicate solc", cborMap(solc, solc), false},
		{"duplicate experimental", cborMap(experimental, experimental), false},
		{"two hash keys", cborMap(ipfs, bzzr1), false},
		{"both bzzr keys", cborMap(bzzr0, bzzr1), false},
		{"unknown key", cborMap(entry("other", cborTrueHex)), false},
		{"empty map", cborMap(), false},
		{"four entries", cborMap(ipfs, solc, experimental, entry("solc", cborBytes(3))), false},
		{"truncated value", cborMap(entry("solc", "4300")), false},
		{"missing value", cborMap(cborText("solc")), false},
		{"bytes after the map", cborMap(solc) + "00", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := hex.DecodeString(tt.blob)
			require.NoError(t, err)
			_, ok := parseSolcMetadata(b)
			assert.Equal(t, tt.want, ok)
		})
	}
}

// Metadata tails, including the 2-byte length, as official solc releases
// append them to the runtime bytecode of a one-function contract.
var solcTails = []struct{ name, tail string }{
	{"0.4.26", "a165627a7a72305820d6f286e2c7d68cf9f0a64e6a34bbdec4a2eb58311330460cca8d49e497d2cec00029"},
	{"0.4.26 experimental", "a265627a7a72305820b6b9781d78bb141a3ec71787d6707c747740896ba08bf5fba3ec530b4ab4b2a56c6578706572696d656e74616cf50037"},
	{"0.5.17", "a265627a7a7231582099d95cc423c2ca335c5b5f694a7bc14cb996160a1695ac4fd1434607bef2c01064736f6c63430005110032"},
	{"0.5.17 experimental", "a365627a7a723158200c3308582c616d2f559dcf7016d881f98382ab7d2c918aec8569e09f3a2875736c6578706572696d656e74616cf564736f6c63430005110040"},
	{"0.6.12", "a2646970667358221220430bd7230dabf4cc365a4a6ff20a1dbd5015f13b609e138e4e5d363dd37d863864736f6c634300060c0033"},
	{"0.6.12 ABIEncoderV2", "a26469706673582212205840af2c5873daefedf7f84832a698c6e64997565390661c9621e06ef91b587564736f6c634300060c0033"},
	{"0.6.12 bytecodeHash none", "a164736f6c634300060c000a"},
	{"0.6.12 bzzr1", "a265627a7a723158206a0ee54c4cb479217df0b82a28ef2200b82f4bef42084f2c47e8899e2dc3217464736f6c634300060c0032"},
	{"0.8.20", "a2646970667358221220321a0354dd9b4c6d5c396ae035f5a99673ef8e856ad95deb407883aa1ed7416064736f6c63430008140033"},
	{"0.8.20 SMTChecker", "a2646970667358221220c001523deb76fb21b1b49872c4178ca38f9ac982689936d1e4ca66d0994277a864736f6c63430008140033"},
	{"0.8.20 bytecodeHash none", "a164736f6c6343000814000a"},
	{"0.8.20 bzzr1", "a265627a7a7231582042130ce37c1c30a54f0c3cb2db05ee181ff9fd4c291a3c167bf92cdaaa86a19564736f6c63430008140032"},
	{"0.8.20 viaIR", "a264697066735822122093564dce0d14c598dcf7290c68c1651c628e492a488639f63224dfee9ef7911d64736f6c63430008140033"},
	{"0.8.30", "a2646970667358221220e497d401250983da93917c9c82b0faae45cca8b842c108ea2b023118382d051f64736f6c634300081e0033"},
	{"0.8.30 SMTChecker", "a264697066735822122076d26d0145bd35cc0a88957a4dbef9e69d60e0e593c0296b6bfc77b1781f5bef64736f6c634300081e0033"},
	{"0.8.30 bytecodeHash none", "a164736f6c634300081e000a"},
	{"0.8.30 bzzr1", "a265627a7a72315820919f991e4588adb9361fe67e969a7ccacde1b8c2fbf46eb8da4a326c96a8c43764736f6c634300081e0032"},
	{"0.8.30 viaIR", "a2646970667358221220caf68f16fb1fdfc12abad64fcfd2a835b63d536003766d875004247478f0e51f64736f6c634300081e0033"},
}

func TestStripMetadataRealSolcTails(t *testing.T) {
	const code = "6080604052348015600e575f5ffd5b50"
	v := &ContractVerifier{config: &Config{}}
	for _, tt := range solcTails {
		t.Run(tt.name, func(t *testing.T) {
			n, err := hex.DecodeString(tt.tail[len(tt.tail)-4:])
			require.NoError(t, err)
			require.Equal(t, len(tt.tail)/2-2, int(binary.BigEndian.Uint16(n)), "fixture is damaged")
			assert.Equal(t, code, v.stripMetadata(code+tt.tail))
		})
	}
}

// With appendCBOR false (0.8.20 and 0.8.30) the code ends in instructions.
func TestStripMetadataWithoutCBOR(t *testing.T) {
	const code = "846055565b9291505056"
	v := &ContractVerifier{config: &Config{}}
	assert.Equal(t, code, v.stripMetadata(code))
}
