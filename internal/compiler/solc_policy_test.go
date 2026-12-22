package compiler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	policyCommit      = "+commit.a1b79de6"
	policyOtherCommit = "+commit.0badc0de"
	policyFull        = dlVersion + policyCommit
	policyOtherFull   = dlVersion + policyOtherCommit
	// policySolc stands in for solc: it answers with one contract.
	policySolc = "#!/bin/sh\ncat >/dev/null\nprintf '%s' " +
		`'{"contracts":{"contract.sol":{"A":{"abi":[],"metadata":"","evm":{"deployedBytecode":{"object":"aa"}}}}}}'` + "\n"
)

// buildHost serves a list.json of the given builds, each with policySolc as
// its binary.
type buildHost struct {
	srv        *httptest.Server
	listHits   atomic.Int32
	binaryHits atomic.Int32
	listFails  atomic.Bool
	// listBody, when set, replaces the build list.
	listBody atomic.Pointer[string]
	// corrupt makes the host serve binaries that miss their checksum.
	corrupt atomic.Bool
	// hold, when set, runs before a binary is written.
	hold func()
}

type listedEntry struct{ version, path, prerelease string }

// entry is the list.json entry of the release build with this full version.
func entry(t *testing.T, full string) listedEntry {
	t.Helper()
	_, prefix, ext := dlPlatform(t)
	short := full[:len(dlVersion)]
	return listedEntry{version: short, path: prefix + "-v" + full + ext}
}

func newBuildHost(t *testing.T, entries ...listedEntry) *buildHost {
	t.Helper()
	dir, _, _ := dlPlatform(t)
	h := &buildHost{}
	builds := make([]map[string]string, 0, len(entries))
	for _, e := range entries {
		builds = append(builds, map[string]string{"path": e.path, "version": e.version, "prerelease": e.prerelease, "sha256": "0x" + sumHex(policySolc)})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/"+dir+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/"+dir+"/"+solcListFile {
			h.listHits.Add(1)
			if h.listFails.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if body := h.listBody.Load(); body != nil {
				_, _ = w.Write([]byte(*body))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"builds": builds})
			return
		}
		h.binaryHits.Add(1)
		if h.hold != nil {
			h.hold()
		}
		if h.corrupt.Load() {
			_, _ = w.Write([]byte("corrupt"))
			return
		}
		_, _ = w.Write([]byte(policySolc))
	})
	h.srv = httptest.NewTLSServer(mux)
	t.Cleanup(h.srv.Close)
	return h
}

func (h *buildHost) compiler(t *testing.T, allowed ...string) *SolcCompiler {
	t.Helper()
	return &SolcCompiler{
		config:          &Config{BinDir: t.TempDir(), MaxCompilationTime: 10, AutoDownload: true, AllowedVersions: allowed},
		downloadBaseURL: h.srv.URL,
		downloadClient:  h.srv.Client(),
	}
}

func compileWith(sc *SolcCompiler, version string) error {
	_, err := sc.Compile(context.Background(), &CompilationOptions{SourceCode: "contract A {}", CompilerVersion: version})
	return err
}

func installSolc(t *testing.T, sc *SolcCompiler, names ...string) {
	t.Helper()
	for _, name := range names {
		require.NoError(t, os.WriteFile(filepath.Join(sc.config.BinDir, name), []byte(policySolc), 0o755))
	}
}

func binNames(t *testing.T, sc *SolcCompiler) []string {
	t.Helper()
	entries, err := os.ReadDir(sc.config.BinDir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestAllowedVersions(t *testing.T) {
	tests := []struct {
		name    string
		allowed []string
		request string
		ok      bool
	}{
		{"empty list, short", nil, dlVersion, true},
		{"empty list, full", nil, policyFull, true},
		{"release entry, short", []string{dlVersion}, dlVersion, true},
		{"release entry, full", []string{dlVersion}, policyFull, true},
		{"release entry with v", []string{"v" + dlVersion}, dlVersion, true},
		{"build entry, short", []string{policyFull}, dlVersion, true},
		{"build entry, same build", []string{policyFull}, policyFull, true},
		{"build entry, commit case", []string{dlVersion + "+commit.A1B79DE6"}, policyFull, true},
		{"build entry, other build", []string{policyFull}, policyOtherFull, false},
		{"other release, short", []string{"0.8.21"}, dlVersion, false},
		{"other release, full", []string{"0.8.21"}, policyFull, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newBuildHost(t, entry(t, policyFull))
			sc := h.compiler(t, tt.allowed...)

			err := compileWith(sc, tt.request)

			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrVersionNotAllowed)
			require.ErrorIs(t, sc.DownloadVersion(context.Background(), tt.request), ErrVersionNotAllowed)
			assert.Zero(t, h.listHits.Load()+h.binaryHits.Load(), "a refused request never reaches the host")

			installSolc(t, sc, "solc-"+tt.request)
			assert.ErrorIs(t, compileWith(sc, tt.request), ErrVersionNotAllowed, "an installed build is refused too")
		})
	}
}

func TestConfigValidateAllowedVersions(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AllowedVersions = []string{"0.8.20", "v0.8.21", policyFull}
	require.NoError(t, cfg.Validate())

	for _, bad := range []string{"", "0.8", "latest", "0.8.20+commit.", "../0.8.20", "vv0.8.20"} {
		cfg.AllowedVersions = []string{bad}
		assert.ErrorIs(t, cfg.Validate(), ErrInvalidVersion, "%q", bad)
	}
}

func TestBuildEntryRefusesOtherListedBuild(t *testing.T) {
	h := newBuildHost(t, entry(t, policyOtherFull))
	sc := h.compiler(t, policyFull)

	require.ErrorIs(t, compileWith(sc, dlVersion), ErrVersionNotAllowed)
	assert.Zero(t, h.binaryHits.Load())
	assertBinDirEmpty(t, sc)
}

// TestBuildEntryPassesOverOtherFiles: a file the list does not permit, or
// whose commit cannot be told, does not get in the way of the permitted build.
func TestBuildEntryPassesOverOtherFiles(t *testing.T) {
	const noCommit, permitted, other = "solc-" + dlVersion, "solc-" + policyFull, "solc-" + policyOtherFull
	tests := []struct {
		name     string
		files    []string
		download bool
		want     string
	}{
		{"no commit, download", []string{noCommit}, true, permitted},
		{"no commit, no download", []string{noCommit}, false, ""},
		{"no commit beside the permitted build", []string{noCommit, permitted}, false, permitted},
		{"other build beside the permitted build", []string{other, permitted}, false, permitted},
		{"other build, download", []string{other}, true, permitted},
		{"other build, no download", []string{other}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := newBuildHost(t, entry(t, policyFull)).compiler(t, policyFull)
			sc.config.AutoDownload = tt.download
			installSolc(t, sc, tt.files...)

			path, err := sc.ensureCompilerAvailable(context.Background(), dlVersion)

			if tt.want == "" {
				require.ErrorIs(t, err, ErrVersionNotAllowed)
				assert.ErrorContains(t, err, "commit")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, filepath.Base(path))
		})
	}
}

func TestShortAndFullRequestShareOneFile(t *testing.T) {
	h := newBuildHost(t, entry(t, policyFull))
	sc := h.compiler(t)

	require.NoError(t, compileWith(sc, dlVersion))
	require.NoError(t, compileWith(sc, policyFull))
	require.NoError(t, sc.DownloadVersion(context.Background(), dlVersion+"+commit.A1B79DE6"))

	assert.Equal(t, int32(1), h.binaryHits.Load())
	assert.Equal(t, []string{"solc-" + policyFull}, binNames(t, sc))
}

func TestDownloadRejectsInvalidListedVersion(t *testing.T) {
	_, prefix, ext := dlPlatform(t)
	for _, full := range []string{dlVersion + "+commit.zz", "0.8.21" + policyCommit} {
		h := newBuildHost(t, listedEntry{version: dlVersion, path: prefix + "-v" + full + ext})
		sc := h.compiler(t)

		require.ErrorIs(t, sc.DownloadVersion(context.Background(), dlVersion), ErrInvalidVersion, full)
		assert.Zero(t, h.binaryHits.Load())
		assertBinDirEmpty(t, sc)
	}
}

func TestShortRequestSkipsPrerelease(t *testing.T) {
	nightly := entry(t, policyOtherFull)
	nightly.prerelease = "nightly.2023.5.10"
	sc := newBuildHost(t, nightly, entry(t, policyFull)).compiler(t)

	require.NoError(t, sc.DownloadVersion(context.Background(), dlVersion))
	assert.Equal(t, []string{"solc-" + policyFull}, binNames(t, sc))
}

// TestCommitCase: commits are hexadecimal, so their case means nothing in the
// allow list, the build list or a file name.
func TestCommitCase(t *testing.T) {
	const upperFull = dlVersion + "+commit.A1B79DE6"

	h := newBuildHost(t, entry(t, upperFull))
	require.NoError(t, compileWith(h.compiler(t), policyFull), "build list")

	h = newBuildHost(t)
	sc := h.compiler(t, upperFull)
	installSolc(t, sc, "solc-"+policyFull)
	require.NoError(t, compileWith(sc, dlVersion), "allow list against an installed file")
	assert.Zero(t, h.listHits.Load())
}

func TestRefusalComesBeforeTheBuildList(t *testing.T) {
	h := newBuildHost(t, entry(t, policyFull))

	err := compileWith(h.compiler(t, "0.8.21"+policyOtherCommit), dlVersion)

	require.ErrorIs(t, err, ErrVersionNotAllowed)
	assert.Zero(t, h.listHits.Load())
}

// TestSeveralBuildsUseTheListedOne: with auto download the build list says
// which build a request without a commit means.
func TestSeveralBuildsUseTheListedOne(t *testing.T) {
	const third = "solc-" + dlVersion + "+commit.12345678"
	tests := []struct {
		name      string
		files     []string
		downloads int32
	}{
		{"installed", []string{"solc-" + policyFull, "solc-" + policyOtherFull}, 0},
		{"not installed", []string{third, "solc-" + policyOtherFull}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newBuildHost(t, entry(t, policyFull))
			sc := h.compiler(t)
			installSolc(t, sc, tt.files...)

			for range 2 {
				path, err := sc.ensureCompilerAvailable(context.Background(), dlVersion)
				require.NoError(t, err)
				assert.Equal(t, "solc-"+policyFull, filepath.Base(path))
			}
			assert.Equal(t, tt.downloads, h.binaryHits.Load())
		})
	}
}

// TestUnreadableBinDir: a directory that can be entered but not listed still
// serves the file named as requested.
func TestUnreadableBinDir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions do not apply")
	}
	hide := func(sc *SolcCompiler) {
		require.NoError(t, os.Chmod(sc.config.BinDir, 0o300))
		t.Cleanup(func() { _ = os.Chmod(sc.config.BinDir, 0o700) })
	}

	h := newBuildHost(t, entry(t, policyFull))
	installed := h.compiler(t)
	installSolc(t, installed, "solc-"+dlVersion)
	hide(installed)
	require.NoError(t, compileWith(installed, dlVersion))
	assert.Zero(t, h.listHits.Load())

	empty := h.compiler(t)
	hide(empty)
	require.NoError(t, compileWith(empty, dlVersion))
	require.NoError(t, compileWith(empty, dlVersion))
	assert.Equal(t, int32(1), h.binaryHits.Load())

	empty.config.AutoDownload = false
	err := compileWith(empty, dlVersion)
	require.ErrorIs(t, err, ErrCompilerNotFound)
	require.ErrorIs(t, err, os.ErrPermission)
}

// TestInstalledVersionResolution runs with no host and no auto download.
func TestInstalledVersionResolution(t *testing.T) {
	const exe = "solc-"
	tests := []struct {
		name    string
		files   []string
		dirs    []string
		request string
		wantErr error
		mention []string
	}{
		{name: "exact short name first", files: []string{exe + dlVersion, exe + policyFull, exe + policyOtherFull}, request: dlVersion},
		{name: "one build", files: []string{exe + policyFull}, request: dlVersion},
		{name: "full request", files: []string{exe + policyFull, exe + policyOtherFull}, request: policyFull},
		{name: "two builds", files: []string{exe + policyFull, exe + policyOtherFull}, request: dlVersion,
			wantErr: ErrAmbiguousVersion, mention: []string{exe + policyFull, exe + policyOtherFull}},
		{name: "leftovers ignored", files: []string{exe + policyFull + ".bak", exe + policyOtherFull + ".tmp-1", "." + exe + policyFull + ".tmp-2", exe + policyFull}, request: dlVersion},
		{name: "only leftovers", files: []string{exe + policyFull + ".bak"}, request: dlVersion, wantErr: ErrCompilerNotFound},
		{name: "directory", dirs: []string{exe + dlVersion, exe + policyOtherFull}, files: []string{exe + policyFull}, request: dlVersion},
		{name: "longer release", files: []string{exe + "0.8.201" + policyCommit}, request: dlVersion, wantErr: ErrCompilerNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := &SolcCompiler{config: &Config{BinDir: t.TempDir(), MaxCompilationTime: 10}}
			for _, dir := range tt.dirs {
				require.NoError(t, os.Mkdir(filepath.Join(sc.config.BinDir, dir), 0o755))
			}
			installSolc(t, sc, tt.files...)

			err := compileWith(sc, tt.request)

			if tt.wantErr == nil {
				require.NoError(t, err)
				available, err := sc.IsVersionAvailable(tt.request)
				require.NoError(t, err)
				assert.True(t, available)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
			for _, name := range tt.mention {
				assert.ErrorContains(t, err, name)
			}
		})
	}
}

func TestInstalledSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	sc := &SolcCompiler{config: &Config{BinDir: t.TempDir(), MaxCompilationTime: 10}}
	target := filepath.Join(t.TempDir(), "real-solc")
	require.NoError(t, os.WriteFile(target, []byte(policySolc), 0o755))
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(sc.config.BinDir, "solc-0.8.21")))
	require.NoError(t, os.Symlink(filepath.Join(sc.config.BinDir, "gone"), filepath.Join(sc.config.BinDir, "solc-0.8.22")))
	require.NoError(t, os.Symlink(target, filepath.Join(sc.config.BinDir, "solc-"+dlVersion)))

	versions, err := sc.ListVersions()

	require.NoError(t, err)
	assert.Equal(t, []string{dlVersion}, versions)
	require.NoError(t, compileWith(sc, dlVersion))

	// A broken link in the requested place is the operator's to repair, not
	// something to replace with a download.
	h := newBuildHost(t, entry(t, policyFull))
	looped := h.compiler(t)
	loop := filepath.Join(looped.config.BinDir, "solc-"+policyFull)
	require.NoError(t, os.Symlink(loop, loop))
	require.Error(t, compileWith(looped, policyFull))
	assert.Zero(t, h.binaryHits.Load())
}

func TestListVersionsReturnsFullSortedVersions(t *testing.T) {
	sc := &SolcCompiler{config: &Config{BinDir: t.TempDir()}}
	installSolc(t, sc, "solc-0.8.21", "solc-"+policyFull, "solc-0.8.20", "solc-v0.8.19", "solc-list.json", "not-solc")

	versions, err := sc.ListVersions()

	require.NoError(t, err)
	assert.Equal(t, []string{"0.8.20", policyFull, "0.8.21"}, versions)
	assert.True(t, slices.IsSorted(versions))
}

func TestBuildListCache(t *testing.T) {
	h := newBuildHost(t, entry(t, policyFull))
	sc := h.compiler(t)
	clock := time.Unix(1_000_000, 0)
	sc.now = func() time.Time { return clock }
	missing := func() error { return sc.DownloadVersion(context.Background(), "0.8.99") }

	h.listFails.Store(true)
	require.Error(t, missing())
	h.listFails.Store(false)
	require.ErrorIs(t, missing(), ErrVersionNotListed)
	assert.Equal(t, int32(2), h.listHits.Load(), "a failure is not cached")

	clock = clock.Add(solcListTTL - time.Second)
	require.ErrorIs(t, missing(), ErrVersionNotListed)
	require.NoError(t, sc.DownloadVersion(context.Background(), dlVersion))
	assert.Equal(t, int32(2), h.listHits.Load(), "one list within the lifetime")

	clock = clock.Add(time.Second)
	require.ErrorIs(t, missing(), ErrVersionNotListed)
	assert.Equal(t, int32(3), h.listHits.Load(), "fetched again after the lifetime")

	other := newBuildHost(t, entry(t, policyFull))
	sc.downloadBaseURL, sc.downloadClient = other.srv.URL, other.srv.Client()
	require.ErrorIs(t, missing(), ErrVersionNotListed)
	assert.Equal(t, int32(1), other.listHits.Load(), "another address has its own list")
}

// doneSignal reports the first call of Done, which a waiting caller makes.
type doneSignal struct {
	context.Context
	once  sync.Once
	asked chan struct{}
}

func (d *doneSignal) Done() <-chan struct{} {
	d.once.Do(func() { close(d.asked) })
	return d.Context.Done()
}

func TestDownloadWaitCanBeCancelled(t *testing.T) {
	h := newBuildHost(t, entry(t, policyFull))
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce atomic.Bool
	unblock := func() {
		if releaseOnce.CompareAndSwap(false, true) {
			close(release)
		}
	}
	h.hold = func() { close(started); <-release }
	t.Cleanup(unblock) // runs before the server's Close
	sc := h.compiler(t)

	first := make(chan error, 1)
	go func() { first <- sc.DownloadVersion(context.Background(), policyFull) }()
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiting := &doneSignal{Context: ctx, asked: make(chan struct{})}
	second := make(chan error, 1)
	go func() { second <- sc.DownloadVersion(waiting, policyFull) }()
	// Cancel only once the second caller is at its wait.
	<-waiting.asked
	cancel()

	select {
	case err := <-second:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		unblock()
		<-second
		<-first
		t.Fatal("a cancelled caller kept waiting for another download")
	}
	unblock()
	require.NoError(t, <-first, "the earlier download goes on")
}

// The slot is free here, so only the check before the wait can turn the
// caller away every time.
func TestZeroValueRefusesCancelledDownload(t *testing.T) {
	sc := &SolcCompiler{config: &Config{BinDir: t.TempDir()}}
	installSolc(t, sc, "solc-"+dlVersion)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for range 20 {
		require.ErrorIs(t, sc.DownloadVersion(ctx, dlVersion), context.Canceled)
	}
}

// TestBuildListNotReused: a list that is broken, empty or names a checksum the
// binary misses is read again by the next request.
func TestBuildListNotReused(t *testing.T) {
	for _, body := range []string{"not json", "{}"} {
		h := newBuildHost(t, entry(t, policyFull))
		sc := h.compiler(t)
		h.listBody.Store(&body)
		require.Error(t, compileWith(sc, dlVersion), body)
		h.listBody.Store(nil)
		require.NoError(t, compileWith(sc, dlVersion), body)
	}

	h := newBuildHost(t, entry(t, policyFull))
	sc := h.compiler(t)
	h.corrupt.Store(true)
	require.ErrorIs(t, compileWith(sc, dlVersion), ErrChecksumMismatch)
	h.corrupt.Store(false)
	require.NoError(t, compileWith(sc, dlVersion))
	assert.Equal(t, int32(2), h.listHits.Load())
}
