package postgres

import (
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/0xmhha/indexer-go/pkg/query"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// pkg/app finds the known-token setter with this assertion and refuses to
// start a chain that defines token names when it fails. It is checked here
// because the adapter itself does not import the Pebble package.
var _ storage.KnownTokensConfigurer = (*Store)(nil)

// lateWiredFields are the repository fields newStore leaves empty on purpose:
// the application sets them after the store is open.
var lateWiredFields = map[string]bool{"TokenRepo.fetcher": true}

// TestRepositoriesDoNotReachStore walks every value the repositories hold and
// requires that none leads back to the assembled Store, so a repository calls
// another only through the interface it was given. It also requires every
// wired pointer and interface to be set, and every repository to share the
// Store's coordinator, which block transactions, the execution mode and the
// reserved query connection depend on.
func TestRepositoriesDoNotReachStore(t *testing.T) {
	s := newStore(nil, "", Options{Catalog: &query.Catalog{}})
	w := &wiringWalk{seen: map[wiringVisit]bool{}, coordinator: reflect.ValueOf(s.Pool4Coordinator).Pointer()}
	root := reflect.ValueOf(s).Elem()
	for i := range root.NumField() {
		w.walk(root.Type().Field(i).Name, root.Field(i), true)
	}
	slices.Sort(w.toStore)
	slices.Sort(w.unset)
	slices.Sort(w.otherCoordinator)
	assert.Empty(t, w.toStore, "fields that hold the Store")
	assert.Empty(t, w.unset, "fields newStore did not wire")
	assert.Empty(t, w.otherCoordinator, "fields that hold another coordinator")
}

// wiringVisit identifies a pointer already walked; the type is part of it
// because a struct and its first field share an address.
type wiringVisit struct {
	typ reflect.Type
	ptr uintptr
}

type wiringWalk struct {
	seen             map[wiringVisit]bool
	coordinator      uintptr
	toStore          []string
	unset            []string
	otherCoordinator []string
}

// walk follows v, reached through path. wired is false inside the
// coordinator, whose fields are runtime state that may be empty.
func (w *wiringWalk) walk(path string, v reflect.Value, wired bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			if wired && !lateWiredFields[path] {
				w.unset = append(w.unset, path)
			}
			return
		}
		switch v.Type() {
		case reflect.TypeOf((*Store)(nil)):
			w.toStore = append(w.toStore, path)
			return
		case reflect.TypeOf((*Pool4Coordinator)(nil)):
			if v.Pointer() != w.coordinator {
				w.otherCoordinator = append(w.otherCoordinator, path)
			}
			wired = false
		}
		visit := wiringVisit{v.Type(), v.Pointer()}
		if w.seen[visit] {
			return
		}
		w.seen[visit] = true
		w.walk(path, v.Elem(), wired)
	case reflect.Interface:
		if v.IsNil() {
			if wired && !lateWiredFields[path] {
				w.unset = append(w.unset, path)
			}
			return
		}
		w.walk(path, v.Elem(), wired)
	case reflect.Struct:
		if v.Type() == reflect.TypeOf(Store{}) {
			w.toStore = append(w.toStore, path)
			return
		}
		for i := range v.NumField() {
			w.walk(path+"."+v.Type().Field(i).Name, v.Field(i), wired)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			w.walk(path+"[]", v.Index(i), wired)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			w.walk(path+"[key]", it.Key(), wired)
			w.walk(path+"[]", it.Value(), wired)
		}
	}
}
