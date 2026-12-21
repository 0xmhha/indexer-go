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
// setting has no value: the whole standard error and the exit code.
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
			want: "Error: invalid configuration: RPC endpoint is required\n" + settingsFooter("indexer"),
		},
		{
			name: "database path",
			args: []string{"--log-level", "error", "--rpc", "http://127.0.0.1:1"},
			want: "Error: invalid configuration: database path is required\n" + settingsFooter("indexer"),
		},
		{
			name: "rpc endpoint for resume-check",
			args: []string{"resume-check", "--log-level", "error"},
			want: "Error: invalid configuration: RPC endpoint is required\n" + settingsFooter("indexer resume-check"),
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
