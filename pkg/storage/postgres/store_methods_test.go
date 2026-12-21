package postgres

import (
	"flag"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var updateStoreMethods = flag.Bool("update-store-methods", false, "rewrite testdata/store-methods.txt")

const storeMethodsFile = "testdata/store-methods.txt"

// TestStoreMethodSetUnchanged pins the exported method set of *Store: one
// line per method, name and signature. The Store is split into
// repositories behind an unchanged facade, so callers (port assertions,
// pkg/app, the inspection commands) must see the same methods. The file is
// regenerated with -update-store-methods only for an intended change of the
// surface, never to make an accidental change pass.
func TestStoreMethodSetUnchanged(t *testing.T) {
	typ := reflect.TypeOf((*Store)(nil))
	var lines []string
	for i := 0; i < typ.NumMethod(); i++ {
		m := typ.Method(i)
		var in, out []string
		for j := 1; j < m.Type.NumIn(); j++ { // 0 is the receiver
			in = append(in, m.Type.In(j).String())
		}
		for j := 0; j < m.Type.NumOut(); j++ {
			out = append(out, m.Type.Out(j).String())
		}
		sig := "(" + strings.Join(in, ", ") + ") (" + strings.Join(out, ", ") + ")"
		lines = append(lines, m.Name+sig)
	}
	sort.Strings(lines)
	got := strings.Join(lines, "\n") + "\n"
	if *updateStoreMethods {
		require.NoError(t, os.WriteFile(storeMethodsFile, []byte(got), 0o644))
	}
	want, err := os.ReadFile(storeMethodsFile)
	require.NoError(t, err)
	require.Equal(t, string(want), got)
}
