package multichain

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestManagerConfigHasNoJSONForm: the manager configuration holds the
// chain entries (fallback URLs, sockets, feature settings), so like them
// it has no JSON form that could be served by accident.
func TestManagerConfigHasNoJSONForm(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[ManagerConfig](), reflect.TypeFor[ChainConfig]()} {
		for i := range typ.NumField() {
			f := typ.Field(i)
			_, tagged := f.Tag.Lookup("json")
			require.False(t, tagged, "%s.%s has a json tag", typ.Name(), f.Name)
		}
	}
}
