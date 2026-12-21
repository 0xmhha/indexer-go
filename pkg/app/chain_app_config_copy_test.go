package app

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// These tests characterize how deep chainAppConfig copies the shared
// configuration into a chain's configuration. They pin what the copy shares
// today; they do not say that sharing is right.

// fillDepth bounds fillValue on recursive types (yaml.Node).
const fillDepth = 8

// fillValue sets every field reachable from v, exported or not, to a
// non-zero value: one element per slice, one entry per map, a new value per
// pointer. Functions, channels and interfaces stay nil. v must be settable.
func fillValue(v reflect.Value, depth int) {
	if depth > fillDepth {
		return
	}
	switch v.Kind() {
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

	a := &App{config: global}
	cc0, cc1 := global.MultiChain.Chains[0], global.MultiChain.Chains[1]
	return global, a.newSupervisor().chainAppConfig(&cc0), a.newSupervisor().chainAppConfig(&cc1)
}

// TestChainAppConfigSharesWithGlobal pins which references a chain's
// configuration shares with the shared configuration. The copy is a
// struct copy: every reference chainAppConfig does not replace is shared.
func TestChainAppConfigSharesWithGlobal(t *testing.T) {
	global, child0, child1 := copyFixture(t)

	// Shared with the global configuration by both chains.
	common := []string{
		"Config.API.AllowedOrigins",
		"Config.API.KeyScopes",
		"Config.API.Keys",
		"Config.API.TrustedProxies",
		"Config.AccountAbstraction.EntryPointAddresses",
		"Config.EventBus.Kafka",
		"Config.EventBus.Redis",
		"Config.Indexer.AtomicBlock",
		"Config.Indexer.ProfileSource",
		"Config.Notifications.OperatorLabels",
		"Config.Notifications.Webhook.AllowedHosts",
		"Config.legacyEventBusEnv",
	}
	// The feature section only the global configuration has keeps its
	// enabled pointer and settings; the map itself is new.
	features := []string{
		"Config.Features{shared-only}.Enabled",
		"Config.Features{shared-only}.settings.Alias",
		"Config.Features{shared-only}.settings.Content",
	}

	want0 := slices.Concat(common, features, []string{
		// A chain with a feed keeps the shared window layout.
		"Config.WindowStorage.Volumes",
		"Config.WindowStorage.Windows",
	})
	slices.Sort(want0)
	require.Equal(t, want0, shared(global, child0, "Config"), "chain with a feed")

	want1 := slices.Concat(common, features)
	slices.Sort(want1)
	require.Equal(t, want1, shared(global, child1, "Config"), "chain without a feed")

	// Between the two chains: the shared references above, and nothing
	// of their own entries.
	want01 := slices.Concat(common, features)
	slices.Sort(want01)
	require.Equal(t, want01, shared(child0, child1, "Config"), "two chains")

	// A chain's configuration shares its entry's references, and so with
	// the global configuration's entry: the manager's copies are shallow.
	entry := global.MultiChain.Chains[0]
	require.Same(t, entry.Feed, child0.Source.Feed)
	require.Equal(t, unsafe.SliceData(entry.FallbackEndpoints), unsafe.SliceData(child0.RPC.FallbackEndpoints))
	// The chain's own feature section replaces the global one with the
	// entry's references.
	require.Same(t, entry.Features["x"].Enabled, child0.Features["x"].Enabled)

	// Replaced, so never shared: the feature map, the source, the
	// multichain and operations sections, and a feedless chain's window
	// layout.
	require.NotEqual(t, reflect.ValueOf(global.Features).Pointer(), reflect.ValueOf(child0.Features).Pointer())
	require.Nil(t, child0.Source.Execution)
	require.Nil(t, child0.MultiChain.Chains)
	require.Nil(t, child0.Operations.Capacity)
	require.Nil(t, child0.Operations.Observation)
	require.Nil(t, child1.WindowStorage.Volumes)
	require.Nil(t, child1.WindowStorage.Windows)
}

// TestChainAppConfigMutationLeaks shows what a write through one
// configuration does to the others. No production code writes these
// references after chainAppConfig; the test pins the hazard.
func TestChainAppConfigMutationLeaks(t *testing.T) {
	t.Run("child slice element reaches global and the other chain", func(t *testing.T) {
		global, child0, child1 := copyFixture(t)
		child0.API.TrustedProxies[0] = "changed"
		require.Equal(t, "changed", global.API.TrustedProxies[0])
		require.Equal(t, "changed", child1.API.TrustedProxies[0])
	})
	t.Run("child map entry reaches global and the other chain", func(t *testing.T) {
		global, child0, child1 := copyFixture(t)
		child0.API.Keys["added"] = "key"
		require.Equal(t, "key", global.API.Keys["added"])
		require.Equal(t, "key", child1.API.Keys["added"])
	})
	t.Run("child pointer target reaches global and the other chain", func(t *testing.T) {
		global, child0, child1 := copyFixture(t)
		*child0.Indexer.AtomicBlock = false
		require.False(t, *global.Indexer.AtomicBlock)
		require.False(t, *child1.Indexer.AtomicBlock)
	})
	t.Run("child fallback endpoint reaches the global chain entry", func(t *testing.T) {
		global, child0, _ := copyFixture(t)
		child0.RPC.FallbackEndpoints[0] = "changed"
		require.Equal(t, "changed", global.MultiChain.Chains[0].FallbackEndpoints[0])
		require.NotEqual(t, "changed", global.RPC.FallbackEndpoints[0], "the global endpoint list is not the chain's")
	})
	t.Run("child feature enabled reaches the global section", func(t *testing.T) {
		global, child0, child1 := copyFixture(t)
		*child0.Features["shared-only"].Enabled = false
		require.False(t, *global.Features["shared-only"].Enabled)
		require.False(t, *child1.Features["shared-only"].Enabled)
	})
	t.Run("global change reaches a chain built before it", func(t *testing.T) {
		global, child0, _ := copyFixture(t)
		global.Notifications.OperatorLabels[0] = "changed"
		require.Equal(t, "changed", child0.Notifications.OperatorLabels[0])
	})
	t.Run("feature map and plain fields do not leak", func(t *testing.T) {
		global, child0, child1 := copyFixture(t)
		child0.Features["added"] = config.FeatureConfig{}
		child0.Indexer.Workers = 99
		child0.API.Port = 99
		require.NotContains(t, global.Features, "added")
		require.NotContains(t, child1.Features, "added")
		require.NotEqual(t, 99, global.Indexer.Workers)
		require.NotEqual(t, 99, child1.API.Port)
	})
}
