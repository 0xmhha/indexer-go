package jsonv2_test

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"

	// Every chain bundle: their extensions are the ones that can reach the
	// encoder. TestEveryChainBundleIsChecked keeps this list complete.
	_ "github.com/0xmhha/indexer-go/x/arc/bundle"
	_ "github.com/0xmhha/indexer-go/x/stablenet/bundle"
)

// testKey registers an extension whose form is chosen per test by its value.
// Registration is process wide, so it happens once.
var testKey = func() *model.ExtKey {
	k := model.NewExtKey("test.jsonv2")
	model.RegisterExtCodec(k, noBytes(&model.ExtJSON{
		Names:  []string{"testTop", "testThird"},
		Encode: func(v any) (model.ExtJSONValue, error) { return v.(model.ExtJSONValue), nil },
	}))
	return k
}()

// lastKey sorts after testKey.
var lastKey = func() *model.ExtKey {
	k := model.NewExtKey("test.jsonv2.z")
	model.RegisterExtCodec(k, noBytes(&model.ExtJSON{
		Names:  []string{"testSecond"},
		Encode: func(v any) (model.ExtJSONValue, error) { return v.(model.ExtJSONValue), nil },
	}))
	return k
}()

var hiddenKey = func() *model.ExtKey {
	k := model.NewExtKey("test.jsonv2.hidden")
	model.RegisterExtCodec(k, noBytes(model.NoJSON()))
	return k
}()

func noBytes(j *model.ExtJSON) model.ExtCodec {
	return model.ExtCodec{
		Encode: func(any) ([]byte, error) { return nil, nil },
		Decode: func([]byte) (any, error) { return nil, nil },
		JSON:   j,
	}
}

func TestExtensionForm(t *testing.T) {
	tx := &model.Transaction{}
	tx.Ext.Set(testKey, model.ExtJSONValue{
		Top:    []model.ExtJSONField{{Name: "testTop", Value: "a"}},
		Nested: struct{ B, A int }{1, 2},
	})
	raw := mustTx(t, tx, nil, nil)
	assert.True(t, strings.HasSuffix(string(raw), `"testTop":"a","extensions":{"test.jsonv2":{"B":1,"A":2}}}`), string(raw))
}

func TestExtensionErrors(t *testing.T) {
	field := func(name string) model.ExtJSONValue {
		return model.ExtJSONValue{Top: []model.ExtJSONField{{Name: name, Value: 1}}}
	}
	nested := func(v any) model.ExtJSONValue { return model.ExtJSONValue{Nested: v} }
	twice := model.ExtJSONValue{Top: []model.ExtJSONField{{Name: "testTop", Value: 1}, {Name: "testTop", Value: 2}}}
	tests := map[string]struct {
		key  *model.ExtKey
		v    any
		want error
	}{
		"unregistered":         {model.NewExtKey("test.jsonv2.unregistered"), 1, jsonv2.ErrNoJSONForm},
		"undeclared name":      {testKey, field("other"), jsonv2.ErrExtensionField},
		"same name twice":      {testKey, twice, jsonv2.ErrExtensionField},
		"duplicate key":        {testKey, nested(json.RawMessage(`{"a":1,"a":2}`)), jsonv2.ErrExtensionValue},
		"duplicate key deeper": {testKey, nested([]any{json.RawMessage(`{"b":{"a":1,"\u0061":2}}`)}), jsonv2.ErrExtensionValue},
		"invalid UTF-8":        {testKey, nested(json.RawMessage("\"\xff\"")), jsonv2.ErrExtensionValue},
		"duplicate key on top": {testKey, model.ExtJSONValue{Top: []model.ExtJSONField{
			{Name: "testTop", Value: json.RawMessage(`{"a":1,"a":2}`)}}}, jsonv2.ErrExtensionValue},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			tx := &model.Transaction{}
			tx.Ext.Set(tc.key, tc.v)
			_, err := jsonv2.Transaction(tx, nil, nil)
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

func TestExtensionAbsentValues(t *testing.T) {
	var none *struct{}
	tx := &model.Transaction{}
	tx.Ext.Set(testKey, model.ExtJSONValue{
		Top:    []model.ExtJSONField{{Name: "testTop"}, {Name: "testThird", Value: none}},
		Nested: none,
	})
	raw := keys(t, mustTx(t, tx, nil, nil))
	for _, k := range []string{"testTop", "testThird", "extensions"} {
		assert.NotContains(t, raw, k)
	}
	tx.Ext = nil
	tx.Ext.Set(hiddenKey, 1)
	assert.NotContains(t, keys(t, mustTx(t, tx, nil, nil)), "extensions")
}

// TestExtensionOrder: two extensions are written by name, not in map order.
func TestExtensionOrder(t *testing.T) {
	tx := &model.Transaction{}
	top := func(name string) model.ExtJSONValue {
		return model.ExtJSONValue{Top: []model.ExtJSONField{{Name: name, Value: 1}}, Nested: 2}
	}
	tx.Ext.Set(lastKey, top("testSecond"))
	tx.Ext.Set(testKey, top("testTop"))
	want := `"testTop":1,"testSecond":1,"extensions":{"test.jsonv2":2,"test.jsonv2.z":2}}`
	for range 64 {
		raw := string(mustTx(t, tx, nil, nil))
		require.True(t, strings.HasSuffix(raw, want), raw)
	}
}

func TestExtensionWithoutFormPanics(t *testing.T) {
	for name, form := range map[string]*model.ExtJSON{"nil": nil, "no encoder": {}} {
		assert.Panics(t, func() {
			model.RegisterExtCodec(model.NewExtKey("test.jsonv2.formless"), noBytes(form))
		}, name)
	}
}

func TestExtensionNameCollisionPanics(t *testing.T) {
	for _, name := range []string{"testTop", "extensions", "", "hash", "gasPrice", "root", "blockTimestamp", "totalDifficulty"} {
		assert.Panics(t, func() {
			model.RegisterExtCodec(model.NewExtKey("test.jsonv2.clash"), noBytes(&model.ExtJSON{
				Names:  []string{name},
				Encode: func(any) (model.ExtJSONValue, error) { return model.ExtJSONValue{}, nil },
			}))
		}, name)
	}
}

// TestEveryRegisteredExtensionHasJSONForm fails for an extension a chain
// stores but cannot show, and for one that claims a standard field name.
func TestEveryRegisteredExtensionHasJSONForm(t *testing.T) {
	seen := 0
	for _, k := range model.RegisteredExtKeys() {
		if strings.HasPrefix(k.String(), "test.") {
			continue
		}
		seen++
		form := k.JSON()
		if !assert.NotNil(t, form, "extension %s has no JSON form", k) {
			continue
		}
		for _, n := range form.Names {
			assert.False(t, model.IsStandardJSONName(n), "extension %s claims the standard field %s", k, n)
		}
	}
	assert.GreaterOrEqual(t, seen, 2)
}

func TestEveryChainBundleIsChecked(t *testing.T) {
	bundles, err := filepath.Glob("../../../../x/*/bundle")
	require.NoError(t, err)
	require.NotEmpty(t, bundles)
	src, err := os.ReadFile("extension_test.go")
	require.NoError(t, err)
	for _, b := range bundles {
		assert.Contains(t, string(src), "x/"+filepath.Base(filepath.Dir(b))+"/bundle\"")
	}
}

// TestStandardFieldsListIsComplete: every name the encoder writes for fully
// populated values is reserved against extensions.
func TestStandardFieldsListIsComplete(t *testing.T) {
	fx := fixtures(t)
	b := headerBlock(t, postPragueHeader(), bodyOf())
	b.Size, b.Withdrawals = 1, []model.Withdrawal{{}}
	raws := [][]byte{mustBlock(t, b, jsonv2.BlockOptions{})}
	for _, f := range fx {
		f.receipt.EffectiveGasPrice = big.NewInt(1)
		raws = append(raws, mustTx(t, f.tx, at(f.tx), f.receipt), mustReceipt(t, f.receipt, f.tx))
	}
	for _, raw := range raws {
		for name := range keys(t, raw) {
			assert.True(t, model.IsStandardJSONName(name), name)
		}
	}
	assert.True(t, model.IsStandardJSONName("totalDifficulty"))
}
