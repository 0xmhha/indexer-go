package stablenet_test

import (
	"testing"

	"github.com/0xmhha/indexer-go/x/stablenet"
)

// FuzzDecodeBlock covers the StableNet decoders: the fee delegation
// transaction and the WBFT header hash.
func FuzzDecodeBlock(f *testing.F) {
	v := loadVectors(f)
	for _, raw := range v.Blocks {
		f.Add([]byte(raw))
	}
	p := stablenet.New()
	f.Fuzz(func(t *testing.T, raw []byte) {
		b, err := p.DecodeBlock(raw)
		if err == nil && b == nil {
			t.Fatal("no block and no error")
		}
	})
}

func FuzzDecodeReceipts(f *testing.F) {
	v := loadVectors(f)
	for _, raw := range v.Receipts {
		f.Add([]byte(raw))
	}
	p := stablenet.New()
	f.Fuzz(func(t *testing.T, raw []byte) {
		rs, err := p.DecodeReceipts(raw)
		if err != nil {
			return
		}
		for _, r := range rs {
			for _, l := range r.Logs {
				_ = l.Address
			}
		}
	})
}
