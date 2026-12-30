package app

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/0xmhha/indexer-go/pkg/feature"
)

type orderedService struct {
	name   string
	closed *[]string
}

func (s orderedService) Start(context.Context, feature.ServiceDeps) error { return nil }
func (s orderedService) Close()                                           { *s.closed = append(*s.closed, s.name) }

// TestServiceSetClose: requests look services up while the set closes, and
// the last started closes first.
func TestServiceSetClose(t *testing.T) {
	var closed []string
	var set serviceSet
	for _, n := range []string{"a", "b"} {
		set.add(feature.NamedService{Name: n, Service: orderedService{n, &closed}})
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		set.get("a")
		set.names()
	})
	set.close()
	wg.Wait()
	assert.Equal(t, []string{"b", "a"}, closed)
	assert.Nil(t, set.get("a"))
	assert.False(t, set.opened())
}
