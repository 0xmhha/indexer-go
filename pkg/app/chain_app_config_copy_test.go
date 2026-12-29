package app

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// These tests check that chainAppConfig gives each chain a configuration of
// its own: no map, pointer or slice is shared with the shared configuration,
// its chain entries or another chain.

// fillDepth bounds fillValue on recursive types (yaml.Node). It is past the
// deepest field of the configuration.
const fillDepth = 20

// fillValue sets every field reachable from v, exported or not, to a
// non-zero value: one element per slice, one entry per map, a new value per
// pointer. Functions stay nil. A channel or interface field panics: decide how
// Config.Clone treats it, and whether it can be told apart here. v must be
// settable.
func fillValue(v reflect.Value, depth int) {
	if depth > fillDepth {
		return
	}
	switch v.Kind() {
	case reflect.Chan, reflect.Interface, reflect.UnsafePointer:
		panic(fmt.Sprintf("configuration field of kind %s: %s", v.Kind(), v.Type()))
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Array:
		if v.Len() > 0 {
			fillValue(v.Index(0), depth+1)
		}
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fillValue(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fillValue(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		fillValue(k, depth+1)
		e := reflect.New(v.Type().Elem()).Elem()
		fillValue(e, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Field(i)
			if !f.CanSet() {
				f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
			}
			fillValue(f, depth+1)
		}
	}
}

// sharedRefs returns the paths under which a and b, values of one type,
// hold the same map, pointer or slice backing array. Below a shared value
// everything is shared, so the walk stops there.
func sharedRefs(a, b reflect.Value, path string, out *[]string) {
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			return
		}
		if a.Pointer() == b.Pointer() {
			*out = append(*out, path)
			return
		}
		sharedRefs(a.Elem(), b.Elem(), path, out)
	case reflect.Map:
		if a.IsNil() || b.IsNil() {
			return
		}
		if a.Pointer() == b.Pointer() {
			*out = append(*out, path)
			return
		}
		for _, k := range a.MapKeys() {
			bv := b.MapIndex(k)
			if bv.IsValid() {
				sharedRefs(a.MapIndex(k), bv, fmt.Sprintf("%s{%v}", path, k), out)
			}
		}
	case reflect.Slice:
		if a.Len() == 0 || b.Len() == 0 {
			return
		}
		if a.Pointer() == b.Pointer() {
			*out = append(*out, path)
			return
		}
		for i := range min(a.Len(), b.Len()) {
			sharedRefs(a.Index(i), b.Index(i), fmt.Sprintf("%s[%d]", path, i), out)
		}
	case reflect.Func:
		if !a.IsNil() && a.Pointer() == b.Pointer() {
			*out = append(*out, path)
		}
	case reflect.Struct:
		for i := range a.NumField() {
			sharedRefs(a.Field(i), b.Field(i), path+"."+a.Type().Field(i).Name, out)
		}
	}
}

// shared lists the shared paths of two configuration values, sorted.
func shared[T any](a, b *T, root string) []string {
	var out []string
	sharedRefs(reflect.ValueOf(a).Elem(), reflect.ValueOf(b).Elem(), root, &out)
	slices.Sort(out)
	return out
}

// copyFixture is a shared configuration with every field set and two chain
// entries with every field set; the second has no feed. The chain entries
// are handed over as the manager hands them: value copies of the
// configuration's entries (slices.Clone, then a copy per chain).
func copyFixture(t *testing.T) (global *config.Config, child0, child1 *config.Config) {
	t.Helper()
	global = &config.Config{}
	fillValue(reflect.ValueOf(global).Elem(), 0)
	global.Features["shared-only"] = global.Features["x"]
	global.MultiChain.Chains = append(global.MultiChain.Chains, global.MultiChain.Chains[0])
	fillValue(reflect.ValueOf(&global.MultiChain.Chains[1]).Elem(), 0)
	global.MultiChain.Chains[0].ID, global.MultiChain.Chains[1].ID = "zero", "one"
	global.MultiChain.Chains[1].Feed = nil
	global.WindowStorage.Now = time.Now

	a := &App{config: global}
	cc0, cc1 := global.MultiChain.Chains[0], global.MultiChain.Chains[1]
	return global, a.newSupervisor().chainAppConfig(&cc0), a.newSupervisor().chainAppConfig(&cc1)
}

// What stays shared between configurations: the pointers to a type without
// fields, which hold nothing to change, and the window clock, a function, which
// a chain has only with a feed.
var (
	stayShared          = []string{"Config.EventBus.Kafka", "Config.EventBus.Redis"}
	staySharedWithClock = append(slices.Clone(stayShared), "Config.WindowStorage.Now")
)

// TestChainAppConfigSharesNothing: a chain's configuration shares no
// reference with the shared configuration, its chain entry or another chain,
// apart from those listed above. Every field is filled, so a field added later
// is covered too.
func TestChainAppConfigSharesNothing(t *testing.T) {
	global, child0, child1 := copyFixture(t)

	require.Equal(t, staySharedWithClock, shared(global, global.Clone(), "Config"), "the whole configuration")
	require.Equal(t, staySharedWithClock, shared(global, child0, "Config"), "chain with a feed")
	require.Equal(t, stayShared, shared(global, child1, "Config"), "chain without a feed")
	require.Equal(t, stayShared, shared(child0, child1, "Config"), "two chains")

	// The chain entry's own references are copied too.
	entry := global.MultiChain.Chains[0]
	require.NotSame(t, entry.Feed, child0.Source.Feed)
	require.NotSame(t, unsafe.SliceData(entry.FallbackEndpoints), unsafe.SliceData(child0.RPC.FallbackEndpoints))
	require.NotSame(t, entry.Features["x"].Enabled, child0.Features["x"].Enabled)

	// Replaced sections stay empty.
	require.Nil(t, child0.Source.Execution)
	require.Nil(t, child0.MultiChain.Chains)
	require.Nil(t, child0.Operations.Capacity)
	require.Nil(t, child0.Operations.Observation)
	require.Nil(t, child1.WindowStorage.Volumes)
	require.Nil(t, child1.WindowStorage.Windows)
}

// TestChainAppConfigKeepsValues: the copies hold the shared values.
func TestChainAppConfigKeepsValues(t *testing.T) {
	global, child0, _ := copyFixture(t)
	global.WindowStorage.Now = nil // functions cannot be compared
	child0.WindowStorage.Now = nil
	require.Equal(t, global, global.Clone())
	require.Equal(t, global.API.Keys, child0.API.Keys)
	require.Equal(t, global.Features["shared-only"], child0.Features["shared-only"])
	require.Equal(t, global.WindowStorage, child0.WindowStorage)
	require.Equal(t, global.MultiChain.Chains[0].Feed, child0.Source.Feed)
}
