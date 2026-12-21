package config

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestChainConfigHasNoJSONForm: a chain entry is not served as it is. The
// API copies the fields it serves into its own response type, so a field
// added here is not served by default.
func TestChainConfigHasNoJSONForm(t *testing.T) {
	ct := reflect.TypeFor[ChainConfig]()
	for i := range ct.NumField() {
		f := ct.Field(i)
		_, tagged := f.Tag.Lookup("json")
		require.False(t, tagged, "ChainConfig.%s has a json tag", f.Name)
	}
}
