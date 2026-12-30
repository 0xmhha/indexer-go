package app

import (
	"context"
	"fmt"
	"io"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/0xmhha/indexer-go/pkg/mcp/tools"
)

// MCP has two transports over one server core. The mcp command serves agents
// from the database another process indexes, as an API process does (role.go),
// over standard input and output and with the database only: no node client,
// fetcher, event bus or HTTP server. An API process with mcp.enabled serves
// POST /mcp on its API server. Both build their server from mcpConfig and
// add the tools with addMCPTools.

// mcpConfig is what every MCP server of the engine is built from.
func mcpConfig(build BuildInfo, log *zap.Logger) mcp.Config {
	return mcp.Config{Name: build.Name, Version: build.Version, Logger: log}
}

// addMCPTools registers what every MCP server serves over store: tools,
// resources and prompts are registered here and nowhere else. profile is the
// chain's, nil when the process knows none; cfg has its limits set already.
func addMCPTools(cfg *mcp.Config, store tools.Store, profile chains.Profile) error {
	return tools.Register(cfg, store, tools.Options{MaxAnswerBytes: cfg.Limits.MaxAnswerBytes,
		CoinContract: coinContract(profile)})
}

// httpMCPServer is the server of POST /mcp.
func (a *App) httpMCPServer() (*mcp.Server, error) {
	cfg, err := a.httpMCPConfig()
	if err != nil {
		return nil, err
	}
	if err := addMCPTools(&cfg, a.storage, a.profile); err != nil {
		return nil, err
	}
	return mcp.New(cfg)
}

// httpMCPConfig is mcpConfig with the limits of POST /mcp and the quota of
// each API key.
func (a *App) httpMCPConfig() (mcp.Config, error) {
	connections, err := postgresPoolSize(&a.config.Database)
	if err != nil {
		return mcp.Config{}, err
	}
	// Calls take at most half the pool; the other APIs keep the rest.
	slots := max(1, int(connections)/2)
	// One key leaves a slot to the others. With one slot there is none to
	// leave, and calls run one after another.
	concurrent := a.config.MCP.ConcurrentCalls
	if concurrent == 0 {
		concurrent = constants.DefaultMCPConcurrentCalls
	}
	if most := max(1, slots-1); concurrent > most {
		a.logger.Info("mcp.concurrent_calls lowered so that one key does not take every call slot",
			zap.Int("configured", concurrent), zap.Int("per_key", most), zap.Int("slots", slots))
		concurrent = most
	}
	quota, err := mcp.NewKeyQuota(mcp.QuotaLimits{
		CallsPerMinute:  a.config.MCP.CallsPerMinute,
		ConcurrentCalls: concurrent,
	}, nil)
	if err != nil {
		return mcp.Config{}, err
	}
	cfg := mcpConfig(a.build, a.logger)
	cfg.Quota = quota
	cfg.Limits = mcp.Limits{
		MaxAnswerBytes: a.config.MCP.MaxAnswerBytes,
		MaxConcurrent:  slots,
	}
	return cfg, nil
}

// MCPOptions are the choices of one MCP process that the configuration does
// not hold.
type MCPOptions struct {
	// In and Out carry the protocol; nothing else is written to Out.
	In    io.Reader
	Out   io.Writer
	Build BuildInfo
	// ChainChecked says that the binary refuses other chains when it
	// indexes (StartOptions.CheckChain), which needs a node.
	ChainChecked bool
	// Chain is the profile id of the chain the binary is built for, empty for
	// one that accepts any chain.
	Chain string
}

// ValidateMCPConfig checks that a configuration ValidateConfig accepts is one
// an MCP process can serve.
func ValidateMCPConfig(cfg *config.Config) error {
	if role := cfg.NodeRole(); role != config.RoleAPI {
		return fmt.Errorf("mcp serves a database another process indexes: node.role must be %s, not %s", config.RoleAPI, role)
	}
	// Configuration validation already requires both of the role.
	if !usesPostgres(&cfg.Database) || cfg.MultiChainMode() {
		return fmt.Errorf("mcp needs one database with database.driver %s", config.DriverPostgres)
	}
	if cfg.DeclaredMode() {
		return fmt.Errorf("mcp does not apply to indexer.mode %s: its tools read whole blocks", config.ModeDeclared)
	}
	return nil
}

// ServeMCP serves MCP over opts until the input or ctx ends, which is a
// normal stop (nil). It opens the database read-only.
func ServeMCP(ctx context.Context, cfg *config.Config, log *zap.Logger, opts MCPOptions) error {
	if err := ValidateMCPConfig(cfg); err != nil {
		return err
	}
	for _, msg := range cfg.UnsupportedSettings() {
		log.Warn("Unsupported setting ignored", zap.String("detail", msg))
	}
	if err := opsguard.CheckStartup(cfg.Operations.HaltFile); err != nil {
		return err
	}
	store, err := openStore(ctx, &cfg.Database, true, nil, log)
	if err != nil {
		return fmt.Errorf("failed to open database: %w", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			log.Warn("Failed to close database", zap.Error(err))
		}
	}()
	if opts.ChainChecked {
		log.Warn("The chain of the database is not checked: mcp asks no node", zap.String("binary", opts.Build.Name))
	}
	serverConfig := mcpConfig(opts.Build, log)
	// Nil for a binary of no chain.
	profile, _ := chains.Lookup(opts.Chain)
	if err := addMCPTools(&serverConfig, store, profile); err != nil {
		return err
	}
	server, err := mcp.New(serverConfig)
	if err != nil {
		return err
	}
	log.Info("Serving MCP on standard input and output", storeLocation(&cfg.Database))
	local := mcp.Principal{Label: "local", Scopes: []string{string(middleware.ScopeAgentRead)}}
	if err := server.ServeStdio(ctx, opts.In, opts.Out, local); err != nil {
		return err
	}
	log.Info("MCP client gone or stop requested")
	return nil
}
