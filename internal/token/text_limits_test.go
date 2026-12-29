package token

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

// textContract answers name and symbol with one text and each token's URI
// with that of its id.
type textContract struct {
	EthClient
	text string
	uris map[int64]string
}

func (c textContract) CallContract(_ context.Context, msg ethereum.CallMsg, _ any) ([]byte, error) {
	text := c.text
	if len(msg.Data) > 4 {
		text = c.uris[new(big.Int).SetBytes(msg.Data[4:]).Int64()]
	}
	answer := append(common.BigToHash(big.NewInt(32)).Bytes(), common.BigToHash(big.NewInt(int64(len(text)))).Bytes()...)
	return append(answer, text...), nil
}

// TestMetadataTextIsBounded: a contract cannot make the indexer keep names
// or addresses of any length.
func TestMetadataTextIsBounded(t *testing.T) {
	fetch := func(c textContract, standard TokenStandard) *MetadataResult {
		return NewMetadataFetcher(c, nil).FetchMetadata(t.Context(), common.Address{1}, standard)
	}
	standards := []TokenStandard{StandardERC20, StandardERC721, StandardERC1155}
	for _, tc := range []struct{ name, text, want string }{
		{"short", "Token", "Token"},
		{"longest", strings.Repeat("a", 256), strings.Repeat("a", 256)},
		{"long", strings.Repeat("a", 100_000), strings.Repeat("a", 256)},
		{"characters, not bytes", strings.Repeat("토", 300), strings.Repeat("토", 256)},
		{"zero bytes do not count", strings.Repeat("\x00", 500) + "Token", "Token"},
	} {
		for _, standard := range standards {
			got := fetch(textContract{text: tc.text}, standard)
			require.Equal(t, tc.want, got.Name, "%s %s", tc.name, standard)
			require.Equal(t, tc.want, got.Symbol, "%s %s", tc.name, standard)
		}
	}

	// A cut address would name something else, so a long one is left out and
	// the other token is asked.
	longest := "ipfs://" + strings.Repeat("a", 2048-len("ipfs://")-1) + "/"
	for _, tc := range []struct {
		first, other, want string
	}{
		{longest, "", longest},
		{longest + "/", "", ""},
		{longest + "/", "ipfs://b/", "ipfs://b/"},
	} {
		require.Equal(t, tc.want, fetch(textContract{uris: map[int64]string{1: tc.first, 0: tc.other}}, StandardERC721).BaseURI)
		require.Equal(t, tc.want, fetch(textContract{uris: map[int64]string{0: tc.first, 1: tc.other}}, StandardERC1155).BaseURI)
	}
}
