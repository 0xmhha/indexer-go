package app

import (
	"fmt"

	"github.com/0xmhha/indexer-go/internal/source/replay"
	"github.com/0xmhha/indexer-go/pkg/rpcpool"
	"go.uber.org/zap"
)

// startRPCArchive puts a local endpoint between the indexer and the node:
// a recording proxy (rpc.record_dir) or a replay of an archive
// (rpc.endpoint: replay:///dir). Every RPC user then goes through it.
func (a *App) startRPCArchive() error {
	if dir, ok := replay.ParseEndpoint(a.config.RPC.Endpoint); ok {
		archive, err := replay.Open(dir)
		if err != nil {
			return fmt.Errorf("open replay archive: %w", err)
		}
		a.rpcReplay = replay.NewServer(archive)
		ep, err := replay.Serve(a.rpcReplay)
		if err != nil {
			return err
		}
		a.rpcEndpoint = ep
		a.logger.Info("Replaying recorded RPC archive", zap.String("dir", dir),
			zap.Uint64("first", archive.Manifest().First), zap.Uint64("last", archive.Manifest().Last))
		a.config.RPC.Endpoint = ep.URL
		return nil
	}
	if a.config.RPC.RecordDir != "" {
		w, err := replay.NewWriter(a.config.RPC.RecordDir)
		if err != nil {
			return fmt.Errorf("open RPC record dir: %w", err)
		}
		pool, err := rpcpool.New(rpcpool.Config{
			Endpoints: append([]string{a.config.RPC.Endpoint}, a.config.RPC.FallbackEndpoints...),
			Timeout:   a.config.RPC.Timeout,
			RateLimit: a.config.RPC.RateLimit,
			Logger:    a.logger,
		})
		if err != nil {
			_ = w.Close()
			return err
		}
		ep, err := replay.Serve(replay.NewRecorderVia(pool.Primary(), pool, w))
		if err != nil {
			_ = w.Close()
			return err
		}
		a.shutdown.rpcRecorder, a.rpcEndpoint = w, ep
		a.logger.Info("Recording RPC calls", zap.String("dir", a.config.RPC.RecordDir))
		a.config.RPC.Endpoint = ep.URL
	}
	return nil
}

// stopRPCArchive stops the local endpoint and finishes the recording.
func (a *App) stopRPCArchive() {
	if a.rpcEndpoint != nil {
		_ = a.rpcEndpoint.Close()
		a.rpcEndpoint = nil
	}
	if a.shutdown.rpcRecorder != nil {
		if err := a.shutdown.rpcRecorder.Close(); err != nil {
			a.logger.Error("Failed to finish RPC recording", zap.Error(err))
		}
		a.shutdown.rpcRecorder = nil
	}
}

// backfillCommitHook is a fault-injection point for tests: it runs before
// each block commits during startup recovery (Fetcher.Recover).
var backfillCommitHook func(height uint64) error

// resetCommitHook is another: it runs before the transaction that resets a
// records table and records its new definition commits.
var resetCommitHook func() error
