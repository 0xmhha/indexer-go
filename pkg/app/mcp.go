package app

import (
	"context"
	"fmt"
	"io"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/pkg/mcp"
)

// An MCP process serves agents from the database another process indexes, as
// an API process does (role.go), but over standard input and output and with
// the database only: no node client, fetcher, event bus or HTTP server.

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
	// The tools, resources and prompts that read the store are not there yet.
	server, err := mcp.New(mcp.Config{Name: opts.Build.Name, Version: opts.Build.Version, Logger: log})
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
