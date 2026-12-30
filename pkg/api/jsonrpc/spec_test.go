package jsonrpc

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"runtime"
	"slices"
	"strings"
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
func (emptyNotifications) GetNotification(_ context.Context, id string) (*notifications.Notification, error) {
	// In a state the method changes: cancel takes a pending one, retry a
	// failed one.
	status := notifications.DeliveryStatusFailed
	if id == pendingNotification {
		status = notifications.DeliveryStatusPending
	}
	return &notifications.Notification{Status: status}, nil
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

const pendingNotification = "pending"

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
		if p.Pattern == patternQuantity {
			return "0x1"
		}
		if p.Pattern == patternBlockTag {
			return tagLatest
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
		if p.Items != nil && p.Items.Type == ParamHash {
			return []any{sample(*p.Items)}
		}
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
	// "Exactly one of them" cannot be said by the description.
	if spec.Name == methodIdxGetBlock {
		return map[string]any{idxNumber: "0x1"}
	}
	// Params whose values the description does not list.
	switch spec.Name {
	case methodNotifyCreateSetting:
		out := members(spec.Params)
		out["eventTypes"] = []any{string(notifications.EventTypeBlock)}
		return out
	case methodNotifyCancel:
		return map[string]any{"id": pendingNotification}
	}
	switch spec.ParamStructure {
	case ParamsByName:
		out := members(spec.Params)
		// One of the selectors, which are all optional, has to be given.
		switch spec.Name {
		case methodIdxListERC20Transfers, methodIdxListERC721Transfers, methodIdxListSetCodeAuths:
			out[spec.Params[0].Name] = sample(spec.Params[0])
		}
		return out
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
	require.Len(t, specs, 119)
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
		// The first version that serves the method.
		protocol := ProtocolV1
		if h.registry[method] == nil {
			protocol = ProtocolV2
		}
		_, rpcErr := h.dispatch(ctx, protocol, method, raw)
		return rpcErr
	}
	// decodeLog and getContractABI answer an address or topics that are
	// missing as an ABI that is not there.
	missingIsInternal := map[string]bool{"decodeLog": true, "getContractABI": true}
	missing := func(t *testing.T, method string, params any, why string) {
		t.Helper()
		rpcErr := call(t, method, params)
		if assert.NotNil(t, rpcErr, why) && !missingIsInternal[method] {
			assert.Equal(t, InvalidParams, rpcErr.Code, "%s: %s", why, rpcErr.Message)
		}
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
						missing(t, spec.Name, with(func(m map[string]any) { delete(object(m), p.Name) }), "without "+p.Name)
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

func TestRegistrationPanics(t *testing.T) {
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
	t.Run("a wrong description", func(t *testing.T) {
		restore()
		for _, spec := range []Spec{
			{Name: "test_bad", Access: "write"},
			{Name: "test_bad", ParamStructure: "by-names"},
			{Name: "test_bad", Scope: "admin_abii"},
			{Name: "notification_bad", Scope: middleware.ScopeAdminABI},
			{Name: "notification_bad", Scope: middleware.ScopePublicRead},
		} {
			spec.Handler = noop
			assert.Panics(t, func() { RegisterSpec(spec) }, "%+v", spec)
		}
		assert.NotPanics(t, func() {
			RegisterSpec(Spec{Name: "notification_good", Scope: middleware.ScopeNotifyWrite, Handler: noop})
		})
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
	RegisterSpec(Spec{Name: "test_public", Scope: middleware.ScopePublicRead, NoSnapshot: true, Handler: method("test_public")})
	h, probe := rewindingHandler(t)
	ctx := context.Background()

	_, err := h.HandleMethod(ctx, "test_public", nil)
	require.Nil(t, err, "public_read needs no key")
	_, err = h.HandleMethod(ctx, "test_query", nil)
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
	assert.Equal(t, []string{"test_public", "test_write", "notification_custom", "test_admin"}, ran)
	assert.Equal(t, 1, probe.calls)
	assert.Contains(t, slices.Collect(maps.Keys(h.registry)), "test_echo")
}

// The whole dispatch table: which handler a name runs, the scope it asks for
// and whether it reads inside a snapshot. A change here is a change of the API.
func TestBuiltinDispatchTable(t *testing.T) {
	const notify, admin = "notify_write", "admin_abi"
	type row struct {
		handler, scope string // handler is empty when it is the method's name
		snapshot       bool
	}
	want := map[string]row{
		"decodeLog":                           {"", "", true},
		"eth_blockNumber":                     {"ethBlockNumber", "", true},
		"eth_chainId":                         {"ethChainID", "", false},
		"eth_getBlockByHash":                  {"ethGetBlockByHash", "", true},
		"eth_getBlockByNumber":                {"ethGetBlockByNumber", "", true},
		"eth_getTransactionByHash":            {"ethGetTransactionByHash", "", true},
		"eth_getTransactionReceipt":           {"ethGetTransactionReceipt", "", true},
		"net_version":                         {"netVersion", "", false},
		"rpc_modules":                         {"rpcModules", "", false},
		"web3_clientVersion":                  {"web3ClientVersion", "", false},
		"deleteContractABI":                   {"", admin, false},
		"idx_getBlock":                        {"idxGetBlock", "", true},
		"eth_getBalance":                      {"ethGetBalance", "", true},
		"idx_getBalance":                      {"idxGetBalance", "", true},
		"idx_countTransactions":               {"idxCountTransactions", "", true},
		"idx_getContractCreation":             {"idxGetContractCreation", "", true},
		"idx_getExecutionAccount":             {"idxGetExecutionAccount", "", true},
		"idx_getExecutionCode":                {"idxGetExecutionCode", "", true},
		"idx_getExecutionStorage":             {"idxGetExecutionStorage", "", true},
		"idx_listBalanceHistory":              {"idxListBalanceHistory", "", true},
		"idx_listBlocks":                      {"idxListBlocks", "", true},
		"idx_listContracts":                   {"idxListContracts", "", true},
		"idx_listExecutionCalls":              {"idxListExecutionCalls", "", true},
		"idx_listInternalTransactions":        {"idxListInternalTransactions", "", true},
		"idx_getLatestHeight":                 {"idxGetLatestHeight", "", true},
		"idx_getReceipt":                      {"idxGetReceipt", "", true},
		"idx_getTransaction":                  {"idxGetTransaction", "", true},
		"idx_listTransactions":                {"idxListTransactions", "", true},
		"eth_getFilterChanges":                {"ethGetFilterChanges", "", true},
		"eth_getFilterLogs":                   {"ethGetFilterLogs", "", true},
		"eth_getLogs":                         {"ethGetLogs", "", true},
		"eth_newBlockFilter":                  {"ethNewBlockFilter", "", true},
		"eth_newFilter":                       {"ethNewFilter", "", true},
		"eth_newPendingTransactionFilter":     {"ethNewPendingTransactionFilter", "", true},
		"eth_uninstallFilter":                 {"ethUninstallFilter", "", true},
		"getAddressBalance":                   {"", "", true},
		"getAddressSetCodeInfo":               {"", "", true},
		"getBalanceHistory":                   {"", "", true},
		"getBlock":                            {"", "", true},
		"getBlockByHash":                      {"", "", true},
		"getBlockByTimestamp":                 {"", "", true},
		"getBlockCount":                       {"", "", true},
		"getBlocksByTimeRange":                {"", "", true},
		"getContractABI":                      {"", "", true},
		"getContractCreation":                 {"", "", true},
		"getContractsByCreator":               {"", "", true},
		"getERC20Transfer":                    {"", "", true},
		"getERC20TransfersByAddress":          {"", "", true},
		"getERC20TransfersByToken":            {"", "", true},
		"getERC721Owner":                      {"", "", true},
		"getERC721Transfer":                   {"", "", true},
		"getERC721TransfersByAddress":         {"", "", true},
		"getERC721TransfersByToken":           {"", "", true},
		"getExecutionAccount":                 {"", "", true},
		"getExecutionCalls":                   {"", "", true},
		"getExecutionCode":                    {"", "", true},
		"getExecutionStorage":                 {"", "", true},
		"getInternalTransactions":             {"", "", true},
		"getInternalTransactionsByAddress":    {"", "", true},
		"getLatestHeight":                     {"", "", true},
		"getRecentSetCodeTransactions":        {"", "", true},
		"getSetCodeAuthorization":             {"", "", true},
		"getSetCodeAuthorizationsByAuthority": {"", "", true},
		"getSetCodeAuthorizationsByTarget":    {"", "", true},
		"getSetCodeAuthorizationsByTx":        {"", "", true},
		"getSetCodeTransactionCount":          {"", "", true},
		"getSetCodeTransactionsInBlock":       {"", "", true},
		"getTransactionCount":                 {"", "", true},
		"getTransactionsByAddressFiltered":    {"", "", true},
		"getTxReceipt":                        {"", "", true},
		"getTxResult":                         {"", "", true},
		"listContractABIs":                    {"", "", true},
		"notification_cancel":                 {"cancelNotification", notify, false},
		"notification_checkExpressions":       {"checkNotificationExpressions", notify, false},
		"notification_createSetting":          {"createNotificationSetting", notify, false},
		"notification_deleteSetting":          {"deleteNotificationSetting", notify, false},
		"notification_get":                    {"getNotification", notify, false},
		"notification_getHistory":             {"getDeliveryHistory", notify, false},
		"notification_getSetting":             {"getNotificationSetting", notify, false},
		"notification_getSettings":            {"getNotificationSettings", notify, false},
		"notification_getStats":               {"getNotificationStats", notify, false},
		"notification_list":                   {"getNotifications", notify, false},
		"notification_retry":                  {"retryNotification", notify, false},
		"notification_test":                   {"testNotificationSetting", notify, false},
		"notification_updateSetting":          {"updateNotificationSetting", notify, false},
		"notify_cancelNotification":           {"notifyCancelNotification", notify, false},
		"notify_checkExpressions":             {"notifyCheckExpressions", notify, false},
		"notify_createSetting":                {"notifyCreateSetting", notify, false},
		"notify_deleteSetting":                {"notifyDeleteSetting", notify, false},
		"notify_getNotification":              {"notifyGetNotification", notify, false},
		"notify_getSetting":                   {"notifyGetSetting", notify, false},
		"notify_getStats":                     {"notifyGetStats", notify, false},
		"notify_listDeliveryHistory":          {"notifyListDeliveryHistory", notify, false},
		"notify_listNotifications":            {"notifyListNotifications", notify, false},
		"notify_listSettings":                 {"notifyListSettings", notify, false},
		"notify_retryNotification":            {"notifyRetryNotification", notify, false},
		"notify_testSetting":                  {"notifyTestSetting", notify, false},
		"notify_updateSetting":                {"notifyUpdateSetting", notify, false},
		"rpc.discover":                        {"discover", "", false},
		"setContractABI":                      {"", admin, false},

		"idx_getERC20Transfer":          {"idxGetERC20Transfer", "", true},
		"idx_listERC20Transfers":        {"idxListERC20Transfers", "", true},
		"idx_getERC721Transfer":         {"idxGetERC721Transfer", "", true},
		"idx_listERC721Transfers":       {"idxListERC721Transfers", "", true},
		"idx_getERC721Owner":            {"idxGetERC721Owner", "", true},
		"idx_getSetCodeAuthorization":   {"idxGetSetCodeAuthorization", "", true},
		"idx_listSetCodeAuthorizations": {"idxListSetCodeAuthorizations", "", true},
		"idx_getSetCodeInfo":            {"idxGetSetCodeInfo", "", true},
		"idx_listSetCodeTransactions":   {"idxListSetCodeTransactions", "", true},
		"idx_setContractABI":            {"idxSetContractABI", admin, false},
		"idx_getContractABI":            {"idxGetContractABI", "", true},
		"idx_deleteContractABI":         {"idxDeleteContractABI", admin, false},
		"idx_decodeLog":                 {"idxDecodeLog", "", true},
	}

	got := map[string]row{}
	for _, spec := range builtinSpecs() {
		// The version 2 descriptions of a version 1 name are in
		// TestV2LogDispatchTable.
		if !slices.Contains(spec.protocols(), ProtocolV1) && strings.HasPrefix(spec.Name, "eth_") {
			continue
		}
		name := runtime.FuncForPC(reflect.ValueOf(spec.builtin).Pointer()).Name()
		handler := name[strings.LastIndex(name, ".")+1:]
		if handler == spec.Name {
			handler = ""
		}
		got[spec.Name] = row{handler, string(spec.Scope), spec.usesSnapshot()}
	}
	assert.Equal(t, want, got)
}
