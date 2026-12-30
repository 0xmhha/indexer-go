package app

import (
	"context"
	"errors"
	"testing"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmstate"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/feed"
	"github.com/0xmhha/indexer-go/pkg/window"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The assembler's step functions are tested here without an App; the whole
// assembly is characterized in managed_feed_assembly_test.go.

type testFinalityPolicy string

func (p testFinalityPolicy) ID() string { return string(p) }
func (testFinalityPolicy) Checkpoint(context.Context, model.FeedChain) (model.FeedBlock, error) {
	return model.FeedBlock{}, nil
}

func TestManagedFeedAssemblerWithoutApp(t *testing.T) {
	// An invalid feed fails in openProgram, before the node check: neither
	// the client nor the storage (both nil) is touched.
	profileErr := errors.New("profile detection failed")
	s := &managedFeedAssembler{feed: feed.Config{}, profileErr: profileErr}
	_, e := s.assemble(t.Context())
	require.EqualError(t, e, "feed: incomplete or invalid settings")

	// A failed profile detection is reported before any RPC call.
	require.ErrorIs(t, s.checkNode(t.Context(), feed.Program{}), profileErr)
}

func TestManagedFeedAssemblerCopiesAppValues(t *testing.T) {
	cfg := config.NewConfig()
	cfg.Source.Feed = &feed.Config{Window: "arc", Consumer: "c"}
	log := zap.NewNop()
	profileErr := errors.New("no profile")
	a := &App{config: cfg, logger: log, profileErr: profileErr}
	s := a.newManagedFeedAssembler()
	require.Same(t, cfg, s.config)
	require.Same(t, log, s.logger)
	require.Equal(t, profileErr, s.profileErr)
	require.NotNil(t, s.observeRaw)
	require.NotNil(t, s.buildFetcher)
	// The feed settings are a copy taken when the assembler is made.
	cfg.Source.Feed.Consumer = "changed"
	require.Equal(t, "c", s.feed.Consumer)
}

func TestManagedFeedFinalityConflict(t *testing.T) {
	finalized := &model.FeedBlock{Number: 1}
	cases := []struct {
		name   string
		old    capture.State
		policy string
		want   bool
	}{
		{name: "none", old: capture.State{}, policy: "", want: false},
		{name: "first policy", old: capture.State{}, policy: "p", want: false},
		{name: "same policy", old: capture.State{FinalityPolicy: "p"}, policy: "p", want: false},
		{name: "other policy", old: capture.State{FinalityPolicy: "p"}, policy: "q", want: true},
		{name: "policy dropped", old: capture.State{FinalityPolicy: "p"}, policy: "", want: true},
		{name: "finalized without policy, still none", old: capture.State{Finalized: finalized}, policy: "", want: false},
		{name: "finalized without policy, now one", old: capture.State{Finalized: finalized}, policy: "p", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, finalityConflict(tc.old, tc.policy))
		})
	}
	require.Empty(t, finalityPolicyID(nil))
	require.Equal(t, "p", finalityPolicyID(testFinalityPolicy("p")))
}

func TestManagedFeedStateStreamDescriptors(t *testing.T) {
	anchor := model.FeedBlock{Chain: model.FeedChain{ID: "1", GenesisHash: common.Hash{1}}, Hash: common.Hash{1}}
	stream, required, e := stateStreamDescriptors(nil, anchor)
	require.NoError(t, e)
	require.Nil(t, stream)
	require.Nil(t, required)

	c := stateProofConfig()
	want, e := c.Descriptor(anchor)
	require.NoError(t, e)
	stream, required, e = stateStreamDescriptors(c, anchor)
	require.NoError(t, e)
	require.Equal(t, &want, stream)
	require.Nil(t, required)

	c.Required = true
	stream, required, e = stateStreamDescriptors(c, anchor)
	require.NoError(t, e)
	require.Same(t, stream, required)
	require.True(t, required.Required)

	c.StartHeight = 0
	_, _, e = stateStreamDescriptors(c, anchor)
	require.Error(t, e)
}

func TestManagedFeedWindowBindingFormat(t *testing.T) {
	// The recorded binding is durable: its bytes must not change.
	opts := window.Options{Volume: window.VolumeSpec{ID: "vol", Root: "/v"}, Path: "/v/raw", Reservation: "r"}
	require.Equal(t, `{"Volume":"vol","Root":"/v","Path":"/v/raw","Reservation":"r"}`, string(windowBinding(opts)))
	require.Equal(t, "app/feed-window/v1", feedWindowBindingKey)
}

func TestManagedFeedProjectionDescriptor(t *testing.T) {
	anchor := model.FeedBlock{Chain: model.FeedChain{ID: "1", GenesisHash: common.Hash{1}}, Hash: common.Hash{1}}
	profile := evm.New("test")
	p := feed.Program{Anchor: anchor, Profile: profile, BlobCapability: model.BlobCapability{Version: 1}}
	workers := []string{"summary", model.SourceSearchWorker}
	d := projectionDescriptor(p, workers, nil)
	require.EqualValues(t, 1, d.Version)
	require.Equal(t, anchor, d.Anchor)
	require.Equal(t, workers, d.Workers)
	require.Equal(t, &model.SourceSearchDescriptor{Version: 1, Profile: profile.ID()}, d.SourceSearch)
	require.Nil(t, d.SourceLookup)
	require.Equal(t, &p.BlobCapability, d.BlobCapability)
	require.NotSame(t, &p.BlobCapability, d.BlobCapability)
	require.Nil(t, d.Telemetry)
	require.Nil(t, d.StateProofs)
	require.Nil(t, d.CallTraces)
	// The workers are copied.
	workers[0] = "changed"
	require.Equal(t, "summary", d.Workers[0])

	d = projectionDescriptor(p, []string{model.SourceLookupWorker}, nil)
	require.Nil(t, d.SourceSearch)
	require.Equal(t, &model.SourceLookupDescriptor{Version: 1, Profile: profile.ID()}, d.SourceLookup)
}

func TestManagedFeedNewManagedFeedSession(t *testing.T) {
	anchor := model.FeedBlock{Chain: model.FeedChain{ID: "1", GenesisHash: common.Hash{1}}, Hash: common.Hash{1}}
	cfg := config.NewConfig()
	cfg.WindowStorage = window.Layout{Windows: map[string]window.WindowConfig{"arc": {Volume: "v"}}}
	log := zap.NewNop()
	var usage []window.Usage
	s := &managedFeedAssembler{config: cfg, feed: feed.Config{Window: "arc"}, logger: log, storage: nil, observeRaw: func(u window.Usage) { usage = append(usage, u) }}
	d := model.SupplementStreamDescriptor{Name: "state"}
	p := feed.Program{Anchor: anchor, Plan: model.CapturePlan{Version: 1}, Profile: evm.New("test")}
	m := s.newManagedFeed(nil, p, nil, &d)
	require.Same(t, log, m.log)
	require.Equal(t, p, m.program)
	require.Nil(t, m.first)
	require.Nil(t, m.telemetry)
	require.Empty(t, m.extraTasks)
	sess := m.session
	require.Same(t, &d, sess.RequiredSupplement)
	require.Equal(t, evmstate.Verifier(p.Profile) != nil, sess.SupplementVerifier != nil)
	require.Same(t, log, sess.Logger)
	sess.OnUsage(window.Usage{})
	require.Len(t, usage, 1)
	require.NotNil(t, sess.OnCommit)
	sess.RequiredSupplement, sess.SupplementVerifier, sess.Logger, sess.OnUsage, sess.OnCommit = nil, nil, nil, nil, nil
	require.Equal(t, capture.SessionConfig{Storage: cfg.WindowStorage, Instance: "arc", Plan: p.Plan, Anchor: anchor}, sess)
}
