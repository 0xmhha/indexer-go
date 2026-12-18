package feature_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/feature"
)

// Handlers read the chain-neutral model only: neither the block nor a
// transaction pair carries a go-ethereum view.
func TestFeatureBlockHasNoGethView(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(feature.Block{}), reflect.TypeOf(feature.TxWithReceipt{})} {
		for i := range typ.NumField() {
			f := typ.Field(i)
			require.False(t, strings.Contains(f.Name, "Geth"), "%s.%s is a go-ethereum view field", typ.Name(), f.Name)
			ft := f.Type
			for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
				ft = ft.Elem()
			}
			require.NotContains(t, ft.PkgPath(), "go-ethereum", "%s.%s", typ.Name(), f.Name)
		}
	}
}
