package cli

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/logger"
	"github.com/0xmhha/indexer-go/pkg/app"
)

func (c *cli) command() *cobra.Command {
	root := &cobra.Command{
		Use:     c.name,
		Short:   "Index an EVM chain and serve it over GraphQL, JSON-RPC, REST and WebSocket",
		Version: version,
		Args:    noArgs,
		// cobra uses its default distance only for its own messages.
		SuggestionsMinimumDistance: 2,
		SilenceErrors:              true,
		SilenceUsage:               true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		RunE: c.runIndexer,
	}
	root.SetVersionTemplate(versionText(c.name))
	root.SetFlagErrorFunc(flagError)
	c.global.Add(root.PersistentFlags())
	c.local.Add(root.Flags())
	root.AddCommand(c.mcpCommand(), c.resumeCommand(), c.versionCommand())
	c.setHelp(root)
	return root
}

func (c *cli) mcpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Serve MCP on standard input and output, read-only",
		Long: `mcp serves the Model Context Protocol to one client over standard input and
output, until the input ends. It reads the PostgreSQL database another process
indexes (node.role api), asks no node and listens on no port. It does not check
which chain the database holds. Logs go to standard error. It serves tools,
resources and prompts that read the indexed data.`,
		Args: noArgs,
		RunE: c.runMCP,
	}
}

func (c *cli) runMCP(cmd *cobra.Command, _ []string) error {
	cfg, err := c.config(cmd, false)
	if err != nil {
		return err
	}
	if err := app.ValidateMCPConfig(cfg); err != nil {
		return configError{err: fmt.Errorf("invalid configuration: %w", err)}
	}
	// Standard output carries the protocol only.
	log, err := newLogger(cfg.Log, "stderr")
	if err != nil {
		return fmt.Errorf("failed to initialize logger: %w", err)
	}
	defer func() { _ = log.Sync() }()
	// A client that closes standard output fails the next write, which ends
	// the server as any failure does; the signal would end the process at once.
	signal.Ignore(syscall.SIGPIPE)
	return app.ServeMCP(cmd.Context(), cfg, log, app.MCPOptions{
		In:           cmd.InOrStdin(),
		Out:          cmd.OutOrStdout(),
		Build:        app.BuildInfo{Name: c.name, Version: version, Commit: commit, Time: buildTime},
		ChainChecked: c.chainCheck() != nil,
		Chain:        c.chain,
	})
}

func (c *cli) resumeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "resume-check",
		Short: "Check the resume conditions after a capacity halt and remove the halt latch",
		Long: `resume-check samples the resume conditions of operations.capacity (three
samples 30s apart) and removes the halt latch only if they all hold. It never
starts indexing: start the indexer normally afterwards. Halts caused by the
raw window or by integrity failures are not cleared by it.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, log, err := c.load(cmd, false)
			if err != nil {
				return err
			}
			defer func() { _ = log.Sync() }()
			return c.resume(cmd.Context(), cfg, log)
		},
	}
}

func (c *cli) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprint(cmd.OutOrStdout(), versionText(c.name))
			return err
		},
	}
}

func versionText(name string) string {
	return fmt.Sprintf("%s version %s\n  commit: %s\n  built:  %s\n", name, version, commit, buildTime)
}

func (c *cli) runIndexer(cmd *cobra.Command, _ []string) error {
	opts, err := c.run.Options()
	if err != nil {
		return usageError{err: err}
	}
	opts.Build = app.BuildInfo{Name: c.name, Version: version, Commit: commit, Time: buildTime}
	opts.CheckChain = c.chainCheck()
	cfg, log, err := c.load(cmd, true)
	if err != nil {
		return err
	}
	defer func() { _ = log.Sync() }()
	return c.start(cmd.Context(), cfg, log, opts)
}

// load reads the configuration (defaults, file, environment, then the
// flags given), validates it and builds the logger. withLocal applies the
// indexing command's own flags too.
func (c *cli) load(cmd *cobra.Command, withLocal bool) (*config.Config, *zap.Logger, error) {
	cfg, err := c.config(cmd, withLocal)
	if err != nil {
		return nil, nil, err
	}
	log, err := newLogger(cfg.Log)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to initialize logger: %w", err)
	}
	return cfg, log, nil
}

func (c *cli) config(cmd *cobra.Command, withLocal bool) (*config.Config, error) {
	changed := cmd.Flags().Changed
	// The default file is optional; a file given with --config must exist.
	path := c.file.Path
	if !changed("config") {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			path = ""
		}
	}
	cfg, err := config.LoadUnvalidated(path)
	if err != nil {
		return nil, configError{err: fmt.Errorf("failed to load configuration: %w", err)}
	}
	c.global.ApplyTo(cfg, changed)
	if withLocal {
		c.local.ApplyTo(cfg, changed)
	}
	if err := app.ValidateConfig(cfg); err != nil {
		return nil, configError{err: fmt.Errorf("invalid configuration: %w", err), hint: c.missingHint(err, withLocal)}
	}
	return cfg, nil
}

// missingHint says, one line per setting, where the required settings err
// reports missing can be given: the flag (when the command takes it), the
// environment variable and the configuration file. The flags and variables
// come from the flag definitions of cmd/flags. It is "" for other errors.
func (c *cli) missingHint(err error, withLocal bool) string {
	var missing *config.MissingSettingError
	if !errors.As(err, &missing) {
		return ""
	}
	var b strings.Builder
	for _, key := range missing.Keys {
		f, onCommand := c.global.Lookup(key)
		if !onCommand {
			var defined bool
			if f, defined = c.local.Lookup(key); !defined {
				fmt.Fprintf(&b, "Give %s in the --config file.\n", key)
				continue
			}
			onCommand = withLocal
		}
		if onCommand {
			fmt.Fprintf(&b, "Give %s with --%s, the %s environment variable or the --config file.\n", key, f.Name, f.Env)
		} else {
			fmt.Fprintf(&b, "Give %s with the %s environment variable or the --config file.\n", key, f.Env)
		}
	}
	return b.String()
}

// newLogger builds the logger of a command. The console format writes to
// outputs, standard output without any; the json format writes to standard
// error.
func newLogger(l config.LogConfig, outputs ...string) (*zap.Logger, error) {
	if l.Format == "json" || l.Format == "production" {
		return logger.NewProductionWithLevel(l.Level)
	}
	return logger.NewWithConfig(&logger.Config{Level: l.Level, Encoding: "console", Development: true, OutputPaths: outputs})
}
