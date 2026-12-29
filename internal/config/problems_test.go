package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/execwire/configfile"
)

// hiddenValue stands for a DSN or an API key: no message may repeat it.
const hiddenValue = "do-not-print-this-value"

// TestLoadNamesTheProblem: a refused file names the setting and its line,
// and never a value.
func TestLoadNamesTheProblem(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want []string
	}{
		"unknown section":         {"rpc:\n  endpoint: x\nstorage:\n  address_indexing: " + hiddenValue + "\n", []string{"line 3: unknown setting"}},
		"unknown key":             {"api:\n  prot: " + hiddenValue + "\n", []string{"line 2: api: unknown setting"}},
		"every problem":           {"api:\n  prot: 1\n  port: " + hiddenValue + "\nlogs: {}\n", []string{"line 2: api: unknown setting", "line 3: api.port: expected a whole number", "line 4: unknown setting"}},
		"duplicate key":           {"api:\n  port: 1\n  port: 2\n", []string{"line 3: api.port: given twice"}},
		"empty section":           {"api:\n  port: 1\nindexer:\n", []string{"line 3: indexer: empty; remove it or give it a value"}},
		"value of a section":      {"indexer: " + hiddenValue + "\n", []string{"line 1: indexer: expected a section"}},
		"section for a value":     {"api:\n  port:\n    a: " + hiddenValue + "\n", []string{"line 2: api.port: expected a whole number"}},
		"section for a list":      {"api:\n  allowed_origins:\n    a: " + hiddenValue + "\n", []string{"line 2: api.allowed_origins: expected a list"}},
		"wrong boolean":           {"api:\n  enabled: " + hiddenValue + "\n", []string{"line 2: api.enabled: expected true or false"}},
		"wrong duration":          {"rpc:\n  timeout: " + hiddenValue + "\n", []string{"line 2: rpc.timeout: expected a duration such as 10s"}},
		"list entry":              {"multichain:\n  chains:\n    - id: a\n      nope: " + hiddenValue + "\n", []string{"line 4: multichain.chains[0]: unknown setting"}},
		"map entry":               {"api:\n  keys:\n    " + hiddenValue + ":\n      a: b\n", []string{"line 3: api.keys.*: expected text"}},
		"feature enabled":         {"features:\n  dex.pools:\n    enabled: " + hiddenValue + "\n", []string{"line 3: features.*.enabled: expected true or false"}},
		"section read by itself":  {"rpc:\n  endpoint: x\noperations:\n  halt_flie: " + hiddenValue + "\n", []string{"line 4: operations: unknown setting"}},
		"alias":                   {"log: &l\n  level: info\napi: *l\n", []string{"line 3: api: YAML aliases are not supported"}},
		"merge key":               {"api:\n  <<: {port: 1}\n", []string{"line 2: api: YAML merge keys are not supported"}},
		"not YAML":                {"api:\n  port: 1\n bad: [" + hiddenValue + "\n", []string{"or later: not valid YAML"}},
		"a list, not settings":    {"- " + hiddenValue + "\n", []string{"line 1: expected a section"}},
		"two documents":           {"log:\n  level: info\n---\nlog:\n  level: info\n", []string{"more than one YAML document"}},
		"no settings":             {"# nothing\n", []string{"no settings"}},
		"nested too deep":         {strings.Repeat("[", 40) + strings.Repeat("]", 40), []string{"nested too deep"}},
		"keys one level too high": {"api:\n  keys:\n  " + hiddenValue + ": ops\n", []string{"line 3: api: unknown setting"}},
		"key on the top level":    {hiddenValue + ": ops\n" + hiddenValue + ": ops\n", []string{"line 1: unknown setting", "line 2: given twice"}},
		"alias in a null map":     {"api:\n  keys: !!null {a: &x foo, b: *x}\n", []string{"line 2: api.keys: YAML aliases are not supported"}},
		"merge key in a null map": {"api:\n  keys: !!null {<<: {a: b}}\n", []string{"line 2: api.keys: YAML merge keys are not supported"}},
		"alias in a null list":    {"api:\n  allowed_origins: !!null [&x foo, *x]\n", []string{"line 2: api.allowed_origins[1]: YAML aliases are not supported"}},
		"text after a value":      {"api:\n  port: 1\n  host: 'x' " + hiddenValue + "\n", []string{"or later: not valid YAML"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := NewConfig().LoadFromFile(writeConfig(t, tc.body))
			require.ErrorIs(t, err, configfile.ErrInput)
			for _, want := range tc.want {
				require.ErrorContains(t, err, want)
			}
			require.NotContains(t, err.Error(), hiddenValue)
		})
	}
}

// TestLoadLimitsTheProblemsItNames keeps the message of a file that is no
// configuration short.
func TestLoadLimitsTheProblemsItNames(t *testing.T) {
	var b strings.Builder
	for i := range 50 {
		b.WriteString("a" + strings.Repeat("b", i) + ": 1\n")
	}
	err := NewConfig().LoadFromFile(writeConfig(t, b.String()))
	require.ErrorIs(t, err, configfile.ErrInput)
	require.Equal(t, 10, strings.Count(err.Error(), "unknown setting"))
	require.ErrorContains(t, err, "and 40 more")
}

// TestLoadFollowsSymbolicLinks: the operator names the file, and Kubernetes
// mounts a ConfigMap as links (config.yaml -> ..data/config.yaml, ..data ->
// a dated directory).
func TestLoadFollowsSymbolicLinks(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "..2026"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "..2026", "config.yaml"), []byte("api:\n  port: 4321\n"), 0o600))
	require.NoError(t, os.Symlink("..2026", filepath.Join(dir, "..data")))
	link := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.Symlink(filepath.Join("..data", "config.yaml"), link))

	for _, path := range []string{link, filepath.Join(dir, "..data", "config.yaml")} {
		cfg := NewConfig()
		require.NoError(t, cfg.LoadFromFile(path))
		require.Equal(t, 4321, cfg.API.Port)
		_, err := configfile.Read(path)
		require.ErrorIs(t, err, configfile.ErrInput, "the files of the offline tools stay strict")
	}
}

// TestLoadRefusesWhatIsNoFile: nothing but a regular file of a bounded size
// is read, and a pipe without a writer does not block the start.
func TestLoadRefusesWhatIsNoFile(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	require.NoError(t, syscall.Mkfifo(pipe, 0o600))
	large := filepath.Join(dir, "large")
	require.NoError(t, os.WriteFile(large, []byte(strings.Repeat("#", configfile.MaxBytes+1)), 0o600))
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(dir, link))

	for path, want := range map[string]string{
		dir:   "not a regular file",
		link:  "not a regular file",
		pipe:  "not a regular file",
		large: "larger than 1048576 bytes",
	} {
		err := NewConfig().LoadFromFile(path)
		require.ErrorIs(t, err, configfile.ErrInput)
		require.ErrorContains(t, err, want)
	}

	broken := filepath.Join(dir, "broken")
	require.NoError(t, os.Symlink("nowhere", broken))
	require.ErrorIs(t, NewConfig().LoadFromFile(broken), os.ErrNotExist)
}
