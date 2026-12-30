package feature_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/feature"
)

type nopService struct{}

func (nopService) Start(context.Context, feature.ServiceDeps) error { return nil }
func (nopService) Close()                                           {}

type serviceFeature struct {
	name  string
	only  bool
	count int // services registered; 0 means one
	err   error
}

func (f serviceFeature) Name() string      { return f.name }
func (serviceFeature) Requires() []string  { return []string{"svc.absent"} }
func (f serviceFeature) ServiceOnly() bool { return f.only }
func (f serviceFeature) Register(r feature.Registrar) error {
	if f.err != nil {
		return f.err
	}
	for range max(1, f.count) {
		r.(feature.ServiceRegistrar).OnService(nopService{})
	}
	return nil
}

type plainServiceFeature struct{ serviceFeature }

func (plainServiceFeature) Requires() []string { return nil }

var errServiceSettings = errors.New("wrong settings")

func init() {
	feature.Register(serviceFeature{name: "svc.only", only: true})
	feature.Register(serviceFeature{name: "svc.bad", only: true, err: errServiceSettings})
	feature.Register(serviceFeature{name: "svc.other", err: errors.New("must not be registered")})
	feature.Register(plainServiceFeature{serviceFeature{name: "svc.indexing"}})
	feature.Register(plainServiceFeature{serviceFeature{name: "svc.twice", count: 2}})
	feature.Register(serviceFeature{name: "svc.onlytwice", only: true, count: 2})
}

func TestPipelineCollectsServices(t *testing.T) {
	p, err := feature.Build([]string{"svc.indexing"}, feature.Deps{})
	require.NoError(t, err)
	assert.Equal(t, []feature.NamedService{{Name: "svc.indexing", Service: nopService{}}}, p.Services())
	assert.Empty(t, p.Features(), "a service is no block handler")
}

// TestRegisterServices: without a pipeline only ServiceOnly features are
// registered, whatever their requirements, and their errors are not wrapped.
func TestRegisterServices(t *testing.T) {
	got, err := feature.RegisterServices([]string{"svc.other", "svc.only", "svc.unregistered"}, feature.Deps{})
	require.NoError(t, err)
	assert.Equal(t, []feature.NamedService{{Name: "svc.only", Service: nopService{}}}, got)

	_, err = feature.RegisterServices([]string{"svc.bad"}, feature.Deps{})
	assert.Equal(t, errServiceSettings, err)
}

// TestSecondService: a service is named by its feature, so a feature has one.
func TestSecondService(t *testing.T) {
	_, err := feature.Build([]string{"svc.twice"}, feature.Deps{})
	assert.EqualError(t, err, `feature "svc.twice" registers a second service`)
	_, err = feature.RegisterServices([]string{"svc.onlytwice"}, feature.Deps{})
	assert.EqualError(t, err, `feature "svc.onlytwice" registers a second service`)
}
