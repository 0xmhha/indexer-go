package porttest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// RequireMarked calls every exported method of store, but those named in skip,
// with placeholder arguments on a store whose driver fails, and requires each
// error that driverFailed recognizes to be a *port.StoreError. It returns how
// many methods answered such an error. Methods that panic on the placeholder
// arguments are ignored.
func RequireMarked(t *testing.T, ctx context.Context, store any, driverFailed func(error) bool, skip ...string) int {
	t.Helper()
	ignored := map[string]bool{"Close": true}
	for _, name := range skip {
		ignored[name] = true
	}
	value := reflect.ValueOf(store)
	failed := 0
	for i := 0; i < value.NumMethod(); i++ {
		name := value.Type().Method(i).Name
		if ignored[name] {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		for _, err := range callMethod(value.Method(i), callCtx) {
			if !driverFailed(err) {
				continue
			}
			failed++
			var marked *port.StoreError
			if !errors.As(err, &marked) {
				t.Errorf("%s: driver error not marked (%T): %v", name, err, err)
			}
			break
		}
		cancel()
	}
	return failed
}

// callMethod calls method and returns the errors it answers.
func callMethod(method reflect.Value, ctx context.Context) (errs []error) {
	defer func() { _ = recover() }()
	signature := method.Type()
	count := signature.NumIn()
	if signature.IsVariadic() {
		count--
	}
	args := make([]reflect.Value, count)
	for i := range args {
		args[i] = placeholder(signature.In(i), ctx, 0)
	}
	for _, out := range method.Call(args) {
		if err, ok := out.Interface().(error); ok {
			errs = append(errs, err)
		}
	}
	return errs
}

// placeholder returns a small non-zero value of t.
func placeholder(t reflect.Type, ctx context.Context, depth int) reflect.Value {
	if t == reflect.TypeOf((*context.Context)(nil)).Elem() {
		return reflect.ValueOf(&ctx).Elem()
	}
	v := reflect.New(t).Elem()
	if depth > 3 {
		return v
	}
	switch t.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.String:
		v.SetString("x")
	case reflect.Array:
		if v.Len() > 0 {
			v.Index(0).Set(placeholder(t.Elem(), ctx, depth+1))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(t, 1, 1))
		v.Index(0).Set(placeholder(t.Elem(), ctx, depth+1))
	case reflect.Map:
		v.Set(reflect.MakeMap(t))
	case reflect.Pointer:
		v.Set(reflect.New(t.Elem()))
		v.Elem().Set(placeholder(t.Elem(), ctx, depth+1))
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if t.Field(i).IsExported() {
				v.Field(i).Set(placeholder(t.Field(i).Type, ctx, depth+1))
			}
		}
	case reflect.Func:
		v.Set(reflect.MakeFunc(t, func([]reflect.Value) []reflect.Value {
			out := make([]reflect.Value, t.NumOut())
			for i := range out {
				out[i] = reflect.Zero(t.Out(i))
			}
			return out
		}))
	}
	return v
}

// ErrInjected is the failure fault injecting tests give a driver.
var ErrInjected = errors.New("injected driver failure")
