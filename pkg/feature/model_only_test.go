package feature_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/feature"
)

// gethTypesPkg is the package whose types make up the go-ethereum view.
const gethTypesPkg = "github.com/ethereum/go-ethereum/core/types"

// Handlers read the chain-neutral model only: neither the block nor a
// transaction pair carries a go-ethereum core/types value, however deeply
// nested in pointers, collections, functions or structs.
func TestBlockCarriesNoGethView(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(feature.Block{}), reflect.TypeOf(feature.TxWithReceipt{})} {
		require.Empty(t, gethTypesIn(typ, map[reflect.Type]bool{}), "%s", typ.Name())
	}
}

// gethTypesIn lists the core/types types reachable from t.
func gethTypesIn(t reflect.Type, seen map[reflect.Type]bool) []string {
	if seen[t] {
		return nil
	}
	seen[t] = true
	var out []string
	if t.PkgPath() == gethTypesPkg {
		out = append(out, t.String())
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
		out = append(out, gethTypesIn(t.Elem(), seen)...)
	case reflect.Map:
		out = append(out, gethTypesIn(t.Key(), seen)...)
		out = append(out, gethTypesIn(t.Elem(), seen)...)
	case reflect.Func:
		for i := range t.NumIn() {
			out = append(out, gethTypesIn(t.In(i), seen)...)
		}
		for i := range t.NumOut() {
			out = append(out, gethTypesIn(t.Out(i), seen)...)
		}
	case reflect.Struct:
		for i := range t.NumField() {
			out = append(out, gethTypesIn(t.Field(i).Type, seen)...)
		}
	}
	return out
}
