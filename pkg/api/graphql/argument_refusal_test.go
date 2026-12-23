package graphql

import (
	"context"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/notifications"
)

// refusedArgument names the argument a refusal of the case is about, when it
// is not the one whose value the case varies.
func refusedArgument(path, message string) string {
	switch {
	case strings.HasPrefix(message, "startNumber ("):
		return "startNumber"
	case strings.HasPrefix(message, "invalid block range: numberFrom"):
		return "filter.numberFrom"
	case strings.HasPrefix(message, "invalid block range: blockNumberFrom"):
		return "filter.blockNumberFrom"
	case strings.HasPrefix(path, "input.filter."):
		return "input.filter"
	}
	return path
}

// serviceRefusal reports an error of the registration service or of the RPC
// proxy about what an argument names, not about its form.
func serviceRefusal(err error) bool {
	for _, prefix := range []string{"invalid ABI JSON", "contract ", "METHOD_NOT_FOUND"} {
		if strings.HasPrefix(err.Error(), prefix) {
			return true
		}
	}
	return false
}

// Every refusal of an argument says so in its extensions.
func TestArgumentRefusalsCarryExtensions(t *testing.T) {
	failures := 0
	eachArgument(t, func(c argumentCase, path string, input any, calls []string, _ any, err error) {
		// A call means the arguments were accepted.
		if err == nil || len(calls) > 0 || serviceRefusal(err) {
			return
		}
		want := refusedArgument(path, err.Error())
		extended, ok := err.(gqlerrors.ExtendedError)
		var got map[string]any
		if ok {
			got = extended.Extensions()
		}
		if got["code"] != "INVALID_ARGUMENT" || got["argument"] != want {
			if failures++; failures <= 15 {
				t.Errorf("%s %s=%#v (%q): extensions %v, want INVALID_ARGUMENT for %q", c.name, path, input, err, got, want)
			}
		}
	})
	if failures > 0 {
		t.Errorf("%d refusals without the expected extensions", failures)
	}
}

// The extensions reach the response of a request.
func TestArgumentRefusalResponses(t *testing.T) {
	schema, err := NewSchema(&mockStorage{}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ query, message, argument string }{
		{`{ block(number: "x") { number } }`, `invalid block number format: strconv.ParseUint: parsing "x": invalid syntax`, "number"},
		{`{ blocksRange(startNumber: "2", endNumber: "1") { count } }`, `startNumber (2) cannot be greater than endNumber (1)`, "startNumber"},
		{`{ tokenBalances(address: "x") { tokenId } }`, `invalid address format`, "address"},
		{`{ transactionsByAddressFiltered(address: "x", filter: {fromBlock: "1", toBlock: "z"}) { totalCount } }`,
			`failed to parse filter: invalid toBlock: strconv.ParseUint: parsing "z": invalid syntax`, "filter.toBlock"},
		{`{ transactions(filter: {blockNumberFrom: "2", blockNumberTo: "1"}) { totalCount } }`,
			`invalid block range: blockNumberFrom (2) > blockNumberTo (1)`, "filter.blockNumberFrom"},
	} {
		t.Run(tc.argument, func(t *testing.T) {
			res := graphql.Do(graphql.Params{Schema: schema.Schema(), RequestString: tc.query, Context: context.Background()})
			if len(res.Errors) != 1 {
				t.Fatalf("errors: %v", res.Errors)
			}
			if got := res.Errors[0].Message; got != tc.message {
				t.Errorf("message %q, want %q", got, tc.message)
			}
			if ext := res.Errors[0].Extensions; ext["code"] != "INVALID_ARGUMENT" || ext["argument"] != tc.argument {
				t.Errorf("extensions %v", ext)
			}
		})
	}
}

// A notification setting's update names its filter, as its creation does.
func TestSettingUpdateRefusesFilter(t *testing.T) {
	err := applyNotificationSettingUpdates(&notifications.NotificationSetting{},
		map[string]interface{}{"filter": map[string]interface{}{"addresses": []interface{}{"x"}}})
	// Itself, not wrapped: graphql-go would drop its extensions.
	if refused, ok := err.(argumentError); !ok || refused.argument != "input.filter" {
		t.Errorf("refusal %v", err)
	}
}

// Whatever a client sends, the helpers do not panic and read it as the
// library calls they replaced did.
func FuzzArguments(f *testing.F) {
	for _, kind := range []argumentKind{kindAddress, kindHash, kindNumber} {
		for _, input := range kind.inputs() {
			if s, ok := input.(string); ok {
				f.Add(s)
			}
		}
	}
	f.Fuzz(func(t *testing.T, value string) {
		args := map[string]interface{}{"a": value}

		if got := argAddressLenient(value); got != common.HexToAddress(value) {
			t.Errorf("lenient address %s", got)
		}
		if got := argHashLenient(value); got != common.HexToHash(value) {
			t.Errorf("lenient hash %s", got)
		}
		address, err := argAddress(args, "a", "missing", "malformed")
		if (err == nil) != common.IsHexAddress(value) || (err == nil && address != common.HexToAddress(value)) {
			t.Errorf("address %s, %v", address, err)
		}

		want, parseErr := strconv.ParseUint(value, 10, 64)
		got, err := argUint("a", value, "refused")
		if (err == nil) != (parseErr == nil) || (err == nil && got != want) {
			t.Errorf("uint %d, %v", got, err)
		}
		if err != nil && err.Error() != "refused: "+parseErr.Error() {
			t.Errorf("uint message %q", err)
		}
		if lenient, ok := argUintLenient(value); ok != (parseErr == nil) || (ok && lenient != want) {
			t.Errorf("lenient uint %d, %v", lenient, ok)
		}

		wantBig, wantOk := new(big.Int).SetString(value, 10)
		gotBig, err := argBigInt("a", value, "refused")
		if (err == nil) != wantOk || (wantOk && gotBig.Cmp(wantBig) != 0) {
			t.Errorf("big int %v, %v", gotBig, err)
		}
	})
}
