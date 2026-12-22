package jsonrpc

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// emptyNotifications answers every call with nothing, so that the
// notification methods get as far as reading their params.
type emptyNotifications struct{ notifications.Service }

func (emptyNotifications) CreateSetting(_ context.Context, s *notifications.NotificationSetting) (*notifications.NotificationSetting, error) {
	return s, nil
}
func (emptyNotifications) UpdateSetting(_ context.Context, s *notifications.NotificationSetting) (*notifications.NotificationSetting, error) {
	return s, nil
}
func (emptyNotifications) DeleteSetting(context.Context, string) error { return nil }
func (emptyNotifications) GetSetting(context.Context, string) (*notifications.NotificationSetting, error) {
	return &notifications.NotificationSetting{}, nil
}
func (emptyNotifications) ListSettings(context.Context, *notifications.SettingsFilter) ([]*notifications.NotificationSetting, error) {
	return nil, nil
}
func (emptyNotifications) GetNotification(context.Context, string) (*notifications.Notification, error) {
	return nil, nil
}
func (emptyNotifications) ListNotifications(context.Context, *notifications.NotificationsFilter) ([]*notifications.Notification, error) {
	return nil, nil
}
func (emptyNotifications) RetryNotification(context.Context, string) error  { return nil }
func (emptyNotifications) CancelNotification(context.Context, string) error { return nil }
func (emptyNotifications) GetStats(context.Context, string) (*notifications.NotificationStats, error) {
	return nil, nil
}
func (emptyNotifications) GetDeliveryHistory(context.Context, string) ([]*notifications.DeliveryHistory, error) {
	return nil, nil
}
func (emptyNotifications) TestSetting(context.Context, string) (*notifications.DeliveryResult, error) {
	return nil, nil
}
func (emptyNotifications) CheckExpressions(notifications.ExpressionCheck) (*notifications.ExpressionCheckResult, error) {
	return &notifications.ExpressionCheckResult{}, nil
}

// sample returns a value the parameter accepts.
func sample(p ParamDescriptor) any {
	switch p.Type {
	case ParamAddress:
		return "0x1234567890123456789012345678901234567890"
	case ParamHash:
		return "0x1234567890123456789012345678901234567890123456789012345678901234"
	case ParamString, ParamDecimal:
		if p.Name == "abi" {
			return scopeTestABI
		}
		return "1"
	case ParamInteger, ParamNumeric:
		return 1
	case ParamBoolean:
		return true
	case ParamStringOrArray:
		return "0x1234567890123456789012345678901234567890"
	case ParamObject:
		return members(p.Fields)
	case ParamArray:
		return []any{"1"}
	}
	return nil
}

// members returns an object of the required parameters.
func members(params []ParamDescriptor) map[string]any {
	out := map[string]any{}
	for _, p := range params {
		if p.Required {
			out[p.Name] = sample(p)
		}
	}
	return out
}

// minimalParams returns the smallest params the description asks for.
func minimalParams(spec Spec) any {
	switch spec.ParamStructure {
	case ParamsByName:
		return members(spec.Params)
	case ParamsByPosition:
		out := []any{}
		for _, p := range spec.Params {
			if p.Required {
				out = append(out, sample(p))
			}
		}
		return out
	}
	return nil
}

func TestBuiltinSpecsAreDescribed(t *testing.T) {
	specs := builtinSpecs()
	require.Len(t, specs, 60)
	for _, spec := range specs {
		assert.NotEmpty(t, spec.Summary, spec.Name)
		assert.Contains(t, []AccessMode{AccessRead, AccessMutate}, spec.Access, spec.Name)
		assert.Contains(t, []ParamStructure{ParamsByName, ParamsByPosition, ParamsNone}, spec.ParamStructure, spec.Name)
		assert.Equal(t, spec.ParamStructure == ParamsNone, len(spec.Params) == 0, spec.Name)
		var described func([]ParamDescriptor)
		described = func(params []ParamDescriptor) {
			for _, p := range params {
				assert.NotEmpty(t, p.Name, spec.Name)
				assert.NotNil(t, sample(p), "%s: %s has no type", spec.Name, p.Name)
				described(p.Fields)
			}
		}
		described(spec.Params)
	}
}

// The descriptions are written by hand; this holds them to the handlers. A
// request built from a description is accepted, one without a required
// parameter is refused, and so is one with a value of the wrong type under any
// described name (a misspelt name would be ignored instead).
func TestSpecParamsMatchHandlers(t *testing.T) {
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	h := NewHandler(store, zap.NewNop())
	t.Cleanup(h.Close)
	h.SetNotificationService(emptyNotifications{})
	ctx := keyContext("op", middleware.ScopeNotifyWrite, middleware.ScopeAdminABI)

	call := func(t *testing.T, method string, params any) *Error {
		t.Helper()
		var raw json.RawMessage
		if params != nil {
			var marshalErr error
			raw, marshalErr = json.Marshal(params)
			require.NoError(t, marshalErr)
		}
		_, rpcErr := h.HandleMethod(ctx, method, raw)
		return rpcErr
	}
	refused := func(t *testing.T, method string, params any, why string) {
		t.Helper()
		rpcErr := call(t, method, params)
		if assert.NotNil(t, rpcErr, why) {
			assert.Equal(t, InvalidParams, rpcErr.Code, "%s: %s", why, rpcErr.Message)
		}
	}
	wrong := func(p ParamDescriptor) any {
		if p.Type == ParamBoolean {
			return "x"
		}
		return true
	}

	for _, spec := range builtinSpecs() {
		t.Run(spec.Name, func(t *testing.T) {
			if rpcErr := call(t, spec.Name, minimalParams(spec)); rpcErr != nil {
				assert.NotContains(t, []int{MethodNotFound, InvalidParams}, rpcErr.Code, rpcErr.Error())
			}
			// with calls the method with the minimal params changed: edit
			// receives the params object, or the object in the array.
			with := func(edit func(map[string]any)) any {
				params := minimalParams(spec)
				if spec.ParamStructure == ParamsByPosition {
					edit(params.([]any)[0].(map[string]any))
				} else {
					edit(params.(map[string]any))
				}
				return params
			}
			var check func(params []ParamDescriptor, object func(map[string]any) map[string]any)
			check = func(params []ParamDescriptor, object func(map[string]any) map[string]any) {
				for _, p := range params {
					if p.Required {
						refused(t, spec.Name, with(func(m map[string]any) { delete(object(m), p.Name) }), "without "+p.Name)
					}
					refused(t, spec.Name, with(func(m map[string]any) {
						target := object(m)
						// An optional object is not in the minimal params.
						target[p.Name] = wrong(p)
					}), "wrong type of "+p.Name)
					if p.Type == ParamObject && len(p.Fields) > 0 {
						check(p.Fields, func(m map[string]any) map[string]any {
							parent := object(m)
							child, ok := parent[p.Name].(map[string]any)
							if !ok {
								child = members(p.Fields)
								parent[p.Name] = child
							}
							return child
						})
					}
				}
			}
			top := func(m map[string]any) map[string]any { return m }
			if spec.ParamStructure != ParamsByPosition {
				check(spec.Params, top)
				return
			}
			element := spec.Params[0]
			refused(t, spec.Name, []any{}, "without "+element.Name)
			refused(t, spec.Name, []any{wrong(element)}, "wrong type of "+element.Name)
			if element.Type == ParamObject {
				check(element.Fields, top)
			}
		})
	}
}

func TestDuplicateMethodPanics(t *testing.T) {
	noop := func(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) { return nil, nil }
	// restore removes what the test registers: the list is package state.
	restore := func() {
		saved := maps.Clone(extensions)
		t.Cleanup(func() { extensions = saved })
	}

	t.Run("two extensions", func(t *testing.T) {
		restore()
		RegisterMethod("test_twice", noop)
		assert.PanicsWithValue(t, `jsonrpc: method "test_twice" registered twice`, func() { RegisterMutationMethod("test_twice", noop) })
		assert.PanicsWithValue(t, `jsonrpc: method "test_twice" registered twice`, func() {
			RegisterSpec(Spec{Name: "test_twice", Handler: noop})
		})
	})
	t.Run("a built-in name", func(t *testing.T) {
		restore()
		RegisterMethod("getBlock", noop)
		assert.PanicsWithValue(t, `jsonrpc: method "getBlock" is built in and registered again`, func() {
			NewHandler(&mockStorage{}, zap.NewNop())
		})
	})
	t.Run("no handler", func(t *testing.T) {
		restore()
		assert.Panics(t, func() { RegisterSpec(Spec{Name: "test_none"}) })
		assert.Panics(t, func() { RegisterSpec(Spec{Handler: noop}) })
	})
}

// A registered method is run as its Spec says: scope, snapshot, and the rule
// of the notification_ names.
func TestRegisteredSpecDispatch(t *testing.T) {
	saved := maps.Clone(extensions)
	t.Cleanup(func() { extensions = saved })
	ran := []string{}
	method := func(name string) MethodFunc {
		return func(context.Context, MethodDeps, json.RawMessage) (interface{}, *Error) {
			ran = append(ran, name)
			return name, nil
		}
	}
	RegisterMethod("test_query", method("test_query"))
	RegisterMutationMethod("test_write", method("test_write"))
	RegisterMethod("notification_custom", method("notification_custom"))
	RegisterSpec(Spec{Name: "test_admin", Scope: middleware.ScopeAdminABI, NoSnapshot: true, Handler: method("test_admin")})
	h, probe := rewindingHandler(t)
	ctx := context.Background()

	_, err := h.HandleMethod(ctx, "test_query", nil)
	require.NotNil(t, err)
	assert.Equal(t, -32050, err.Code)
	_, err = h.HandleMethod(ctx, "test_write", nil)
	require.Nil(t, err)
	for _, name := range []string{"notification_custom", "test_admin"} {
		_, err = h.HandleMethod(ctx, name, nil)
		require.NotNil(t, err, name)
		assert.Equal(t, Unauthorized, err.Code, name)
	}
	allowed := keyContext("op", middleware.ScopeNotifyWrite, middleware.ScopeAdminABI)
	for _, name := range []string{"notification_custom", "test_admin"} {
		_, err = h.HandleMethod(allowed, name, nil)
		require.Nil(t, err, name)
	}
	assert.Equal(t, []string{"test_write", "notification_custom", "test_admin"}, ran)
	assert.Equal(t, 1, probe.calls)
	assert.Contains(t, slices.Collect(maps.Keys(h.registry)), "test_echo")
}
