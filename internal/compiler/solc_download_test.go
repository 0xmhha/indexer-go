package compiler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	dlVersion    = "0.8.20"
	dlLongSuffix = "+commit.a1b2c3d4"
	dlBinaryBody = "#!/bin/sh\necho fake solc\n"
)

// dlPlatform returns the solc-bin directory and file prefix for this OS.
func dlPlatform(t *testing.T) (dir, prefix, ext string) {
	t.Helper()
	switch runtime.GOOS {
	case "linux":
		return "linux-amd64", "solc-linux-amd64", ""
	case "darwin":
		return "macosx-amd64", "solc-macosx-amd64", ""
	default:
		t.Skip("download tests support linux and darwin only")
		return "", "", ""
	}
}

type fakeSolcHost struct {
	srv        *httptest.Server
	listHits   atomic.Int32
	binaryHits atomic.Int32
}

// newFakeSolcHost serves list.json (advertising listedSum) and the binary body.
func newFakeSolcHost(t *testing.T, listedSum string, listedVersion string, body func(http.ResponseWriter)) *fakeSolcHost {
	t.Helper()
	dir, prefix, ext := dlPlatform(t)
	fileName := prefix + "-v" + dlVersion + dlLongSuffix + ext
	h := &fakeSolcHost{}
	mux := http.NewServeMux()
	mux.HandleFunc("/"+dir+"/list.json", func(w http.ResponseWriter, _ *http.Request) {
		h.listHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"builds": []map[string]string{{
				"path":    fileName,
				"version": listedVersion,
				"sha256":  "0x" + listedSum,
			}},
		})
	})
	mux.HandleFunc("/"+dir+"/"+fileName, func(w http.ResponseWriter, _ *http.Request) {
		h.binaryHits.Add(1)
		body(w)
	})
	h.srv = httptest.NewTLSServer(mux)
	t.Cleanup(h.srv.Close)
	return h
}

func newDownloadCompiler(t *testing.T, h *fakeSolcHost) *SolcCompiler {
	t.Helper()
	return &SolcCompiler{
		config:          &Config{BinDir: t.TempDir(), MaxCompilationTime: 5},
		downloadBaseURL: h.srv.URL,
		downloadClient:  h.srv.Client(),
	}
}

func sumHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func writeBody(s string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { _, _ = w.Write([]byte(s)) }
}

func assertBinDirEmpty(t *testing.T, sc *SolcCompiler) {
	t.Helper()
	entries, err := os.ReadDir(sc.config.BinDir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.Empty(t, names, "bin dir must hold neither the binary nor temp files")
}

func TestDownloadVersionRejectsChecksumMismatch(t *testing.T) {
	h := newFakeSolcHost(t, sumHex("the real binary"), dlVersion, writeBody(dlBinaryBody))
	sc := newDownloadCompiler(t, h)

	err := sc.DownloadVersion(context.Background(), dlVersion+dlLongSuffix)

	require.ErrorIs(t, err, ErrChecksumMismatch)
	assertBinDirEmpty(t, sc)
}

func TestDownloadVersionRejectsOversizeBody(t *testing.T) {
	body := strings.Repeat("x", 65)
	h := newFakeSolcHost(t, sumHex(body), dlVersion, writeBody(body))
	sc := newDownloadCompiler(t, h)
	sc.maxBinaryBytes = 64

	err := sc.DownloadVersion(context.Background(), dlVersion+dlLongSuffix)

	require.ErrorIs(t, err, ErrDownloadTooLarge)
	assertBinDirEmpty(t, sc)
}

func TestDownloadVersionAtomicInstall(t *testing.T) {
	h := newFakeSolcHost(t, sumHex(dlBinaryBody), dlVersion, writeBody(dlBinaryBody))
	sc := newDownloadCompiler(t, h)
	full := dlVersion + dlLongSuffix

	require.NoError(t, sc.DownloadVersion(context.Background(), full))

	path := sc.getCompilerPath(full)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, sumHex(dlBinaryBody), sumHex(string(got)))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())

	entries, err := os.ReadDir(sc.config.BinDir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "only the installed binary remains")
}

// cancelAfterFirstRead cancels a context once the body has been read once,
// so the cancellation lands in the middle of a download.
type cancelAfterFirstRead struct {
	http.RoundTripper
	cancel context.CancelFunc
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.cancel()
	return n, err
}

func (c cancelAfterFirstRead) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.RoundTripper.RoundTrip(r)
	if err != nil || !strings.HasSuffix(r.URL.Path, dlLongSuffix) {
		return resp, err
	}
	resp.Body = cancelBody{ReadCloser: resp.Body, cancel: c.cancel}
	return resp, nil
}

func TestDownloadVersionCancelledLeavesNoFile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A body larger than one read keeps the transfer going after the cancel.
	body := strings.Repeat("y", 1<<20)
	h := newFakeSolcHost(t, sumHex(body), dlVersion, writeBody(body))
	sc := newDownloadCompiler(t, h)
	sc.downloadClient = &http.Client{Transport: cancelAfterFirstRead{
		RoundTripper: h.srv.Client().Transport,
		cancel:       cancel,
	}}

	err := sc.DownloadVersion(ctx, dlVersion+dlLongSuffix)

	require.Error(t, err)
	assertBinDirEmpty(t, sc)
}

func TestDownloadVersionRejectsUnknownVersion(t *testing.T) {
	h := newFakeSolcHost(t, sumHex(dlBinaryBody), dlVersion, writeBody(dlBinaryBody))
	sc := newDownloadCompiler(t, h)

	err := sc.DownloadVersion(context.Background(), "0.4.1"+dlLongSuffix)

	require.ErrorIs(t, err, ErrVersionNotListed)
	assert.Zero(t, h.binaryHits.Load(), "an unlisted version is never fetched")
	assertBinDirEmpty(t, sc)
}

func TestDownloadVersionConcurrentCallsShareOneFetch(t *testing.T) {
	h := newFakeSolcHost(t, sumHex(dlBinaryBody), dlVersion, writeBody(dlBinaryBody))
	sc := newDownloadCompiler(t, h)
	full := dlVersion + dlLongSuffix

	const callers = 10
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- sc.DownloadVersion(context.Background(), full)
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		assert.NoError(t, err)
	}
	assert.Equal(t, int32(1), h.binaryHits.Load(), "binary fetched once")
	_, err := os.Stat(filepath.Join(sc.config.BinDir, filepath.Base(sc.getCompilerPath(full))))
	assert.NoError(t, err)
}
