package compiler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// defaultSolcBaseURL is the official solc binary host.
	defaultSolcBaseURL = "https://binaries.soliditylang.org"
	// solcDownloadTimeout bounds one HTTP request of a download.
	solcDownloadTimeout = 120 * time.Second
	// solcListFile is the build index published beside the binaries.
	solcListFile = "list.json"
	// maxSolcBinaryBytes caps one compiler download (solc binaries are tens of MiB).
	maxSolcBinaryBytes int64 = 128 << 20
	// maxSolcListBytes caps the build index download.
	maxSolcListBytes int64 = 8 << 20
	// solcFileMode is the mode of an installed compiler binary.
	solcFileMode os.FileMode = 0o755
)

// versionRegex validates solc version strings (e.g., "0.8.20", "0.8.20+commit.a1b2c3d4")
var versionRegex = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(\+commit\.[0-9a-fA-F]+)?$`)

// solcWaitDelay bounds how long Wait lingers on solc's output pipes after the
// process was killed by a deadline, so a grandchild holding a pipe cannot
// delay the timeout error.
const solcWaitDelay = time.Second

// allowedEVMVersions lists the --evm-version values solc accepts. A value
// outside this set is refused before solc runs so a request cannot place an
// arbitrary string into solc's option parsing. solc rejects versions it does
// not support itself, so the list is not split per solc version.
var allowedEVMVersions = map[string]struct{}{
	"homestead":        {},
	"tangerineWhistle": {},
	"spuriousDragon":   {},
	"byzantium":        {},
	"constantinople":   {},
	"petersburg":       {},
	"istanbul":         {},
	"berlin":           {},
	"london":           {},
	"paris":            {},
	"shanghai":         {},
	"cancun":           {},
	"prague":           {},
	"osaka":            {},
}

// SolcCompiler implements the Compiler interface using solc binary
type SolcCompiler struct {
	config *Config

	// downloadBaseURL overrides defaultSolcBaseURL; tests point it at a local server.
	downloadBaseURL string
	// downloadClient overrides the default download HTTP client.
	downloadClient *http.Client
	// maxBinaryBytes overrides maxSolcBinaryBytes when positive.
	maxBinaryBytes int64
	// maxListBytes overrides maxSolcListBytes when positive.
	maxListBytes int64
	// downloadMu serializes downloads so concurrent callers of one version fetch it once.
	downloadMu sync.Mutex
}

// NewSolcCompiler creates a new Solidity compiler instance
func NewSolcCompiler(config *Config) (*SolcCompiler, error) {
	if config == nil {
		config = DefaultConfig()
	}

	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	// Create bin directory if it doesn't exist
	if err := os.MkdirAll(config.BinDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create bin directory: %w", err)
	}

	// Create cache directory if caching is enabled
	if config.CacheEnabled {
		if err := os.MkdirAll(config.CacheDir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create cache directory: %w", err)
		}
	}

	return &SolcCompiler{
		config: config,
	}, nil
}

// Compile compiles Solidity source code with the given options
func (s *SolcCompiler) Compile(ctx context.Context, opts *CompilationOptions) (*CompilationResult, error) {
	if err := s.validateCompilationOptions(opts); err != nil {
		return nil, err
	}

	if err := s.ensureCompilerAvailable(ctx, opts.CompilerVersion); err != nil {
		return nil, err
	}

	// solc runs in a directory of its own, so a relative BinDir has to be
	// resolved here, against the process's directory.
	solcPath, err := filepath.Abs(s.getCompilerPath(opts.CompilerVersion))
	if err != nil {
		return nil, fmt.Errorf("%w: failed to resolve path: %v", ErrCompilerNotFound, err)
	}
	if err := s.validateSolcPath(solcPath); err != nil {
		return nil, err
	}

	// Check if source code is Standard JSON Input format
	if s.isStandardJsonInput(opts.SourceCode) {
		return s.compileWithStandardJson(ctx, solcPath, opts)
	}

	tmpDir, sourceFile, err := s.prepareSourceFile(opts.SourceCode)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	args := s.buildSolcArgs(opts, sourceFile)

	compileCtx, cancel := s.createCompilationContext(ctx, opts)
	defer cancel()

	output, err := s.executeSolcCommand(compileCtx, tmpDir, solcPath, args)
	if err != nil {
		return nil, err
	}

	result, err := s.parseCompilationOutput(output, opts.ContractName)
	if err != nil {
		return nil, fmt.Errorf("failed to parse compilation output: %w", err)
	}

	result.CompilerVersion = opts.CompilerVersion

	return result, nil
}

// isStandardJsonInput checks if the source code is in Standard JSON Input format
func (s *SolcCompiler) isStandardJsonInput(sourceCode string) bool {
	trimmed := strings.TrimSpace(sourceCode)
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	// Quick check for Standard JSON Input markers
	return strings.Contains(trimmed, `"language"`) && strings.Contains(trimmed, `"sources"`)
}

// compileWithStandardJson compiles using Standard JSON Input format
func (s *SolcCompiler) compileWithStandardJson(ctx context.Context, solcPath string, opts *CompilationOptions) (*CompilationResult, error) {
	workDir, err := newWorkDir()
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	compileCtx, cancel := s.createCompilationContext(ctx, opts)
	defer cancel()

	// Execute solc with --standard-json flag
	cmd := exec.CommandContext(compileCtx, solcPath, "--standard-json")
	cmd.Dir = workDir // empty: sources come only from the input
	cmd.Stdin = strings.NewReader(opts.SourceCode)
	cmd.WaitDelay = solcWaitDelay

	output, err := cmd.Output()
	if err != nil {
		if compileCtx.Err() == context.DeadlineExceeded {
			return nil, ErrTimeout
		}
		// For standard-json, errors are usually in the output JSON
		if exitErr, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("%w: %s", ErrCompilationFailed, string(exitErr.Stderr))
		}
		return nil, fmt.Errorf("%w: %v", ErrCompilationFailed, err)
	}

	return s.parseStandardJsonOutput(output, opts.ContractName)
}

// parseStandardJsonOutput parses the Standard JSON Output from solc
func (s *SolcCompiler) parseStandardJsonOutput(output []byte, contractName string) (*CompilationResult, error) {
	var jsonOutput struct {
		Errors []struct {
			Severity string `json:"severity"`
			Message  string `json:"message"`
		} `json:"errors"`
		Contracts map[string]map[string]struct {
			Abi json.RawMessage `json:"abi"`
			Evm struct {
				Bytecode struct {
					Object string `json:"object"`
				} `json:"bytecode"`
				DeployedBytecode struct {
					Object              string                          `json:"object"`
					ImmutableReferences map[string][]ImmutableReference `json:"immutableReferences"`
				} `json:"deployedBytecode"`
			} `json:"evm"`
			Metadata string `json:"metadata"`
		} `json:"contracts"`
	}

	if err := json.Unmarshal(output, &jsonOutput); err != nil {
		return nil, fmt.Errorf("failed to parse Standard JSON output: %w", err)
	}

	// Check for compilation errors
	for _, e := range jsonOutput.Errors {
		if e.Severity == "error" {
			return nil, fmt.Errorf("%w: %s", ErrCompilationFailed, e.Message)
		}
	}

	if len(jsonOutput.Contracts) == 0 {
		return nil, fmt.Errorf("no contracts found in compilation output")
	}

	// Helper function to convert ABI to string
	abiToString := func(abi json.RawMessage) string {
		if len(abi) == 0 {
			return ""
		}
		return string(abi)
	}

	// Parse contractName - it may be in "path/to/file.sol:ContractName" format
	var targetFileName, targetContractName string
	if contractName != "" {
		if idx := strings.LastIndex(contractName, ":"); idx != -1 {
			// Format: "src/tokens/wKRC.sol:wKRC"
			targetFileName = contractName[:idx]
			targetContractName = contractName[idx+1:]
		} else {
			// Just contract name
			targetContractName = contractName
		}
	}

	// Find the requested contract
	for fileName, contracts := range jsonOutput.Contracts {
		for name, contract := range contracts {
			// If contract name is specified, match it
			if targetContractName != "" {
				// Match by exact contract name
				if name != targetContractName {
					continue
				}
				// If file name is also specified, match it too
				if targetFileName != "" && fileName != targetFileName {
					continue
				}
			}
			// Use deployedBytecode for verification (runtime code, not creation code)
			return &CompilationResult{
				Bytecode:            contract.Evm.DeployedBytecode.Object,
				ABI:                 abiToString(contract.Abi),
				Metadata:            contract.Metadata,
				ImmutableReferences: contract.Evm.DeployedBytecode.ImmutableReferences,
			}, nil
		}
	}

	// If no specific contract found, return the first one
	for _, contracts := range jsonOutput.Contracts {
		for _, contract := range contracts {
			// Use deployedBytecode for verification (runtime code, not creation code)
			return &CompilationResult{
				Bytecode:            contract.Evm.DeployedBytecode.Object,
				ABI:                 abiToString(contract.Abi),
				Metadata:            contract.Metadata,
				ImmutableReferences: contract.Evm.DeployedBytecode.ImmutableReferences,
			}, nil
		}
	}

	return nil, fmt.Errorf("contract %s not found in compilation output", contractName)
}

// validateCompilationOptions validates the compilation options
func (s *SolcCompiler) validateCompilationOptions(opts *CompilationOptions) error {
	if opts == nil {
		return fmt.Errorf("options cannot be nil")
	}

	if opts.SourceCode == "" {
		return fmt.Errorf("source code cannot be empty")
	}

	if opts.CompilerVersion == "" {
		return fmt.Errorf("compiler version cannot be empty")
	}

	if err := validateVersion(opts.CompilerVersion); err != nil {
		return err
	}

	return validateEVMVersion(opts.EVMVersion)
}

// validateEVMVersion accepts an empty value or a name from allowedEVMVersions.
func validateEVMVersion(evmVersion string) error {
	if evmVersion == "" {
		return nil
	}
	if _, ok := allowedEVMVersions[evmVersion]; !ok {
		return fmt.Errorf("%w: %q", ErrInvalidEVMVersion, evmVersion)
	}
	return nil
}

// NormalizeVersion normalizes a compiler version string to the canonical format.
// It strips the leading "v" prefix commonly sent by Etherscan-compatible APIs
// (e.g., "v0.8.28+commit.7893614a" → "0.8.28+commit.7893614a").
func NormalizeVersion(version string) string {
	return strings.TrimPrefix(version, "v")
}

// validateVersion checks that the version string is a valid solc version format
// and does not contain path traversal or shell metacharacters.
func validateVersion(version string) error {
	if !versionRegex.MatchString(version) {
		return fmt.Errorf("%w: version must match semver format (e.g., 0.8.20): %q", ErrInvalidVersion, version)
	}
	return nil
}

// validateSolcPath verifies the resolved solc binary path is within the expected BinDir.
func (s *SolcCompiler) validateSolcPath(solcPath string) error {
	absPath, err := filepath.Abs(solcPath)
	if err != nil {
		return fmt.Errorf("%w: failed to resolve path: %v", ErrCompilerNotFound, err)
	}
	absBinDir, err := filepath.Abs(s.config.BinDir)
	if err != nil {
		return fmt.Errorf("%w: failed to resolve bin dir: %v", ErrCompilerNotFound, err)
	}
	if !strings.HasPrefix(absPath, absBinDir+string(filepath.Separator)) {
		return fmt.Errorf("%w: resolved path %q is outside bin directory %q", ErrCompilerNotFound, absPath, absBinDir)
	}
	return nil
}

// ensureCompilerAvailable checks if compiler is available and downloads if needed
func (s *SolcCompiler) ensureCompilerAvailable(ctx context.Context, version string) error {
	available, err := s.IsVersionAvailable(version)
	if err != nil {
		return fmt.Errorf("failed to check version availability: %w", err)
	}

	if !available {
		if s.config.AutoDownload {
			if err := s.DownloadVersion(ctx, version); err != nil {
				return fmt.Errorf("failed to download compiler: %w", err)
			}
		} else {
			return ErrCompilerNotFound
		}
	}

	return nil
}

// newWorkDir creates the empty directory one solc run uses. The path is
// absolute even when TMPDIR is not, because solc runs inside the directory
// and is given paths below it. The caller removes it.
func newWorkDir() (string, error) {
	tempRoot, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", fmt.Errorf("failed to resolve temp directory: %w", err)
	}
	dir, err := os.MkdirTemp(tempRoot, "solc-compile-*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp directory: %w", err)
	}
	return dir, nil
}

// prepareSourceFile creates a temporary directory and writes the source code to a file
func (s *SolcCompiler) prepareSourceFile(sourceCode string) (tmpDir string, sourceFile string, err error) {
	tmpDir, err = newWorkDir()
	if err != nil {
		return "", "", err
	}

	sourceFile = filepath.Join(tmpDir, "contract.sol")
	if err := os.WriteFile(sourceFile, []byte(sourceCode), 0644); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", "", fmt.Errorf("failed to write source file: %w", err)
	}

	return tmpDir, sourceFile, nil
}

// buildSolcArgs builds the solc command arguments
func (s *SolcCompiler) buildSolcArgs(opts *CompilationOptions, sourceFile string) []string {
	args := []string{
		"--combined-json", "abi,bin,metadata",
		"--optimize",
	}

	if opts.OptimizationEnabled {
		args = append(args, "--optimize-runs", fmt.Sprintf("%d", opts.OptimizationRuns))
	}

	if opts.EVMVersion != "" {
		args = append(args, "--evm-version", opts.EVMVersion)
	}

	args = append(args, sourceFile)

	return args
}

// createCompilationContext creates the context a solc run uses. opts.Timeout,
// when set, is the parent, and MaxCompilationTime is always applied on top so
// a caller context without a deadline cannot lift the limit; the earlier
// deadline wins. The caller must call the returned cancel function.
func (s *SolcCompiler) createCompilationContext(ctx context.Context, opts *CompilationOptions) (context.Context, context.CancelFunc) {
	parent := ctx
	if opts.Timeout != nil {
		parent = opts.Timeout
	}

	return context.WithTimeout(parent, time.Duration(s.config.MaxCompilationTime)*time.Second)
}

// executeSolcCommand executes the solc command in workDir, against which solc
// resolves imports, and returns the output. solcPath is absolute.
func (s *SolcCompiler) executeSolcCommand(ctx context.Context, workDir, solcPath string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, solcPath, args...)
	cmd.Dir = workDir
	cmd.WaitDelay = solcWaitDelay
	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, ErrTimeout
		}
		return nil, fmt.Errorf("%w: %s", ErrCompilationFailed, string(output))
	}

	return output, nil
}

// parseCompilationOutput parses the solc JSON output
func (s *SolcCompiler) parseCompilationOutput(output []byte, contractName string) (*CompilationResult, error) {
	var jsonOutput struct {
		Contracts map[string]struct {
			Abi      json.RawMessage `json:"abi"`
			Bin      string          `json:"bin"`
			Metadata string          `json:"metadata"`
		} `json:"contracts"`
	}

	if err := json.Unmarshal(output, &jsonOutput); err != nil {
		return nil, fmt.Errorf("failed to parse JSON output: %w", err)
	}

	if len(jsonOutput.Contracts) == 0 {
		return nil, fmt.Errorf("no contracts found in compilation output")
	}

	// Helper function to convert ABI to string
	abiToString := func(abi json.RawMessage) string {
		if len(abi) == 0 {
			return ""
		}
		// If it's already a string (quoted), unquote it
		var strAbi string
		if err := json.Unmarshal(abi, &strAbi); err == nil {
			return strAbi
		}
		// Otherwise return raw JSON (array format)
		return string(abi)
	}

	// If contract name is specified, find that specific contract
	if contractName != "" {
		for key, contract := range jsonOutput.Contracts {
			if strings.Contains(key, contractName) {
				return &CompilationResult{
					Bytecode: contract.Bin,
					ABI:      abiToString(contract.Abi),
					Metadata: contract.Metadata,
				}, nil
			}
		}
		return nil, fmt.Errorf("contract %s not found in compilation output", contractName)
	}

	// Otherwise return the first contract
	for _, contract := range jsonOutput.Contracts {
		return &CompilationResult{
			Bytecode: contract.Bin,
			ABI:      abiToString(contract.Abi),
			Metadata: contract.Metadata,
		}, nil
	}

	return nil, fmt.Errorf("no contracts found")
}

// IsVersionAvailable checks if a compiler version is available
func (s *SolcCompiler) IsVersionAvailable(version string) (bool, error) {
	solcPath := s.getCompilerPath(version)
	_, err := os.Stat(solcPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ListVersions returns all available compiler versions
func (s *SolcCompiler) ListVersions() ([]string, error) {
	entries, err := os.ReadDir(s.config.BinDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("failed to read bin directory: %w", err)
	}

	var versions []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, "solc-") {
			version := strings.TrimPrefix(name, "solc-")
			version = strings.TrimSuffix(version, filepath.Ext(version))
			versions = append(versions, version)
		}
	}

	return versions, nil
}

// DownloadVersion downloads a specific compiler version.
//
// The binary is accepted only if its SHA-256 equals the value the host
// publishes in list.json beside it, it is within maxSolcBinaryBytes, and it
// is installed with an atomic rename so a failed or cancelled download leaves
// no executable behind. list.json and the binary share one origin, so this
// guards against corruption and substitution in transit, not against a
// compromised host. If the version is already installed the call is a no-op,
// which also lets concurrent callers of one version fetch it once.
func (s *SolcCompiler) DownloadVersion(ctx context.Context, version string) error {
	if err := validateVersion(version); err != nil {
		return err
	}

	dir, filePrefix, ext, err := solcPlatform()
	if err != nil {
		return err
	}

	baseURL := s.baseURL()
	if !strings.HasPrefix(baseURL, "https://") {
		return fmt.Errorf("%w: solc download url must use https", ErrInvalidVersion)
	}

	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()

	available, err := s.IsVersionAvailable(version)
	if err != nil {
		return fmt.Errorf("failed to check version availability: %w", err)
	}
	if available {
		return nil
	}

	listURL := fmt.Sprintf("%s/%s/%s", baseURL, dir, solcListFile)
	build, err := s.lookupBuild(ctx, listURL, filePrefix, ext, version)
	if err != nil {
		return err
	}

	binaryURL := fmt.Sprintf("%s/%s/%s", baseURL, dir, build.Path)
	return s.fetchAndInstall(ctx, binaryURL, build.sum, s.getCompilerPath(version), version)
}

// solcPlatform returns the solc-bin directory, file prefix and extension of
// the running platform.
func solcPlatform() (dir, filePrefix, ext string, err error) {
	switch runtime.GOOS {
	case "linux":
		return "linux-amd64", "solc-linux-amd64", "", nil
	case "darwin":
		return "macosx-amd64", "solc-macosx-amd64", "", nil
	case "windows":
		return "windows-amd64", "solc-windows-amd64", ".exe", nil
	default:
		return "", "", "", fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}
}

// solcBuild is one list.json entry resolved for download.
type solcBuild struct {
	Path string
	sum  []byte
}

// lookupBuild reads list.json and returns the build for version with its checksum.
func (s *SolcCompiler) lookupBuild(ctx context.Context, listURL, filePrefix, ext, version string) (*solcBuild, error) {
	body, err := s.getBounded(ctx, listURL, s.listLimit())
	if err != nil {
		return nil, fmt.Errorf("failed to fetch solc build list: %w", err)
	}

	var list struct {
		Builds []struct {
			Path       string `json:"path"`
			Version    string `json:"version"`
			Prerelease string `json:"prerelease"`
			SHA256     string `json:"sha256"`
		} `json:"builds"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse solc build list: %w", err)
	}

	wantPath := filePrefix + "-v" + version + ext
	fullVersion := strings.Contains(version, "+commit.")
	for _, b := range list.Builds {
		matches := b.Path == wantPath
		if !fullVersion {
			matches = b.Version == version && b.Prerelease == "" && strings.HasPrefix(b.Path, filePrefix+"-v")
		}
		if !matches {
			continue
		}
		sum, err := hex.DecodeString(strings.TrimPrefix(b.SHA256, "0x"))
		if err != nil || len(sum) != sha256.Size {
			return nil, fmt.Errorf("%w: build list has an invalid sha256 for %s", ErrChecksumMismatch, b.Path)
		}
		return &solcBuild{Path: b.Path, sum: sum}, nil
	}

	return nil, fmt.Errorf("%w: %s", ErrVersionNotListed, version)
}

// getBounded fetches url and reads at most limit bytes; a longer body is an error.
func (s *SolcCompiler) getBounded(ctx context.Context, url string, limit int64) ([]byte, error) {
	resp, err := s.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrDownloadTooLarge
	}
	return data, nil
}

// get issues a GET and requires status 200. The caller closes the body.
func (s *SolcCompiler) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download compiler: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("failed to download compiler: status %d", resp.StatusCode)
	}
	return resp, nil
}

// fetchAndInstall downloads url into a temporary file in BinDir, checks size
// and SHA-256, then renames it to dest. The temporary file never survives a failure.
func (s *SolcCompiler) fetchAndInstall(ctx context.Context, url string, wantSum []byte, dest, version string) (err error) {
	limit := s.binaryLimit()

	resp, err := s.get(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ContentLength > limit {
		return ErrDownloadTooLarge
	}

	// The leading dot keeps the file out of ListVersions while it is incomplete.
	tmp, err := os.CreateTemp(s.config.BinDir, ".solc-"+version+".tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary compiler file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("failed to save compiler binary: %w", err)
	}
	if n > limit {
		return ErrDownloadTooLarge
	}
	if !bytes.Equal(hasher.Sum(nil), wantSum) {
		return ErrChecksumMismatch
	}

	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("failed to save compiler binary: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("failed to save compiler binary: %w", err)
	}
	// A caller that cancelled must not get an installed binary, even when
	// the transfer finished before the cancellation reached the body read.
	if err = ctx.Err(); err != nil {
		return fmt.Errorf("failed to install compiler binary: %w", err)
	}
	if err = os.Chmod(tmpPath, solcFileMode); err != nil {
		return fmt.Errorf("failed to set compiler permissions: %w", err)
	}
	if err = os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("failed to install compiler binary: %w", err)
	}
	return nil
}

// binaryLimit returns the size limit of a compiler binary.
func (s *SolcCompiler) binaryLimit() int64 {
	if s.maxBinaryBytes > 0 {
		return s.maxBinaryBytes
	}
	return maxSolcBinaryBytes
}

// listLimit returns the size limit of list.json.
func (s *SolcCompiler) listLimit() int64 {
	if s.maxListBytes > 0 {
		return s.maxListBytes
	}
	return maxSolcListBytes
}

// baseURL returns the download host, honoring the test override.
func (s *SolcCompiler) baseURL() string {
	if s.downloadBaseURL != "" {
		return strings.TrimRight(s.downloadBaseURL, "/")
	}
	return defaultSolcBaseURL
}

// httpClient returns the download client, honoring the test override.
func (s *SolcCompiler) httpClient() *http.Client {
	if s.downloadClient != nil {
		return s.downloadClient
	}
	return &http.Client{Timeout: solcDownloadTimeout}
}

// Close releases compiler resources
func (s *SolcCompiler) Close() error {
	// No resources to release for now
	return nil
}

// getCompilerPath returns the path to the compiler binary for a specific version
func (s *SolcCompiler) getCompilerPath(version string) string {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	return filepath.Join(s.config.BinDir, fmt.Sprintf("solc-%s%s", version, ext))
}
