package app

import (
	"fmt"
	"os"
	"testing"
	"time"

	"go.uber.org/goleak"
)

// leakSettle bounds the extra wait for goroutines that end shortly after
// their owner closed them. goleveldb starts mpoolDrain outside the database's
// wait group (leveldb/db.go:149) and after Close it waits time.After(1s)
// (leveldb/db_state.go:110-112). go-ethereum's in-memory p2p node database
// (p2p/enode/nodedb.go:89-95) uses it, so every test that starts a p2p server
// leaves one such goroutine for up to a second. goleak v1.3.0 retries for only
// about 0.43s and exports no option to wait longer.
const (
	leakSettle   = 2 * time.Second
	leakInterval = 100 * time.Millisecond
)

// TestMain fails the package's tests when a goroutine outlives them. It polls
// goleak.Find for at most leakSettle instead of ignoring any function, so a
// goroutine that never ends still fails the run.
func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 {
		deadline := time.Now().Add(leakSettle)
		err := goleak.Find()
		for err != nil && time.Now().Before(deadline) {
			time.Sleep(leakInterval)
			err = goleak.Find()
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "goleak: %v\n", err)
			code = 1
		}
	}
	os.Exit(code)
}
