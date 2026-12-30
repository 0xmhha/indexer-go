package receipts_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/testchain"
)

const declaredKey = "- [merchant, orderId]"

// configFile writes the example's configuration with the replacements,
// pairs of old and new text.
func configFile(t *testing.T, sc *testchain.ReceiptsScenario, rpc string, port int, replace ...string) string {
	t.Helper()
	dir := t.TempDir()
	text := config(sc, rpc, dir, port, 0)
	for i := 0; i < len(replace); i += 2 {
		require.Contains(t, text, replace[i])
		text = strings.Replace(text, replace[i], replace[i+1], 1)
	}
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

const totalsOn = "receipts.totals:\n    enabled: true"
const totalsOff = "receipts.totals:\n    enabled: false"

// TestLookupKeyInEitherOrder: the key may be declared in either order.
func TestLookupKeyInEitherOrder(t *testing.T) {
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	port := freePort(t)
	ix := start(t, configFile(t, sc, srv.URL(), port, declaredKey, "- [orderId, merchant]"), port)
	ix.waitCursor(t, uint64(sc.Chain.Len()-1))
	code, body := ix.get(receiptPath(sc.Payments[1]))
	require.Equal(t, http.StatusOK, code, "%v", body)
	assert.Equal(t, "1200", body["amount"])
}

// TestLookupNeedsItsTable: with a configuration the lookup cannot read, the
// binary does not start, or, without receipts.totals, the lookup answers an
// error; it never answers that a settled order is not indexed.
func TestLookupNeedsItsTable(t *testing.T) {
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	for name, c := range map[string]struct {
		replace []string
		want    string
	}{
		"another key":     {[]string{declaredKey, "- [device]"}, "key [merchant, orderId]"},
		"the feature off": {[]string{"records:\n    enabled: true", "records:\n    enabled: false", "mode: declared", "mode: full"}, "records"},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(binary(t), "--config", configFile(t, sc, srv.URL(), freePort(t), c.replace...))
			out := &strings.Builder{}
			cmd.Stdout, cmd.Stderr = out, out
			require.NoError(t, cmd.Start())
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				require.Error(t, err)
				assert.Contains(t, out.String(), c.want)
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				<-done
				t.Fatal("started with a table the lookup cannot read")
			}

			port := freePort(t)
			ix := start(t, configFile(t, sc, srv.URL(), port, append([]string{totalsOn, totalsOff}, c.replace...)...), port)
			require.Eventually(t, func() bool { _, b := ix.get("/healthz"); return b["cursor"] == float64(sc.Chain.Len()-1) },
				30*time.Second, 20*time.Millisecond)
			code, body := ix.get(receiptPath(sc.Payments[1]))
			assert.Equal(t, http.StatusInternalServerError, code, "%v", body)
		})
	}
}
