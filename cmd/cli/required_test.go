package cli

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// settingsFooter is what the command line adds to every invalid
// configuration of command.
func settingsFooter(command string) string {
	return "Settings come from defaults, the --config file, INDEXER_* environment variables and flags, later ones winning.\n" +
		"Run '" + command + " --help' for the flags and the settings they set.\n"
}

// TestMissingRequiredSettingMessage pins what a user sees when a required
// setting has no value: the whole standard error and the exit code. The
// error line is the configuration's; the line after it names the flag (on
// a command that takes it) and the environment variable from cmd/flags.
func TestMissingRequiredSettingMessage(t *testing.T) {
	// The required values may come from the environment; none must here.
	t.Setenv("INDEXER_RPC_ENDPOINT", "")
	t.Setenv("INDEXER_DB_PATH", "")
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{
			name: "rpc endpoint",
			args: []string{"--log-level", "error"},
			want: "Error: invalid configuration: RPC endpoint is required\n" +
				"Give rpc.endpoint with --rpc, the INDEXER_RPC_ENDPOINT environment variable or the --config file.\n" +
				settingsFooter("indexer"),
		},
		{
			name: "database path",
			args: []string{"--log-level", "error", "--rpc", "http://127.0.0.1:1"},
			want: "Error: invalid configuration: database path is required\n" +
				"Give database.path with --db, the INDEXER_DB_PATH environment variable or the --config file.\n" +
				settingsFooter("indexer"),
		},
		{
			name: "rpc endpoint for resume-check",
			args: []string{"resume-check", "--log-level", "error"},
			// resume-check takes no --rpc.
			want: "Error: invalid configuration: RPC endpoint is required\n" +
				"Give rpc.endpoint with the INDEXER_RPC_ENDPOINT environment variable or the --config file.\n" +
				settingsFooter("indexer resume-check"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run(t, nil, tc.args...)
			require.Equal(t, exitFailure, r.code)
			require.False(t, r.started)
			require.False(t, r.resumed)
			require.Equal(t, tc.want, r.stderr)
		})
	}
}
