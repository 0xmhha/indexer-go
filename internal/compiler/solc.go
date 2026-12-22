package compiler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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
	// solcListTTL is how long a fetched build index is reused.
	solcListTTL = 10 * time.Minute
	// maxSolcBinaryBytes caps one compiler download (solc binaries are tens of MiB).
	maxSolcBinaryBytes int64 = 128 << 20
	// maxSolcListBytes caps the build index download.
	maxSolcListBytes int64 = 8 << 20
	// solcFileMode is the mode of an installed compiler binary.
	solcFileMode os.FileMode = 0o755

	// solidityLanguage is the standard json language of Solidity sources.
	solidityLanguage = "Solidity"
	// singleSourceFile names a single source inside the standard json input.
	singleSourceFile = "contract.sol"
	// contractNameSeparator splits "file.sol:Name".
	contractNameSeparator = ":"
	// defaultEVMVersionName is how Etherscan clients ask for solc's default.
	defaultEVMVersionName = "default"
)

// singleSourceOutputs are what a verification needs of each contract. The
// whole of deployedBytecode brings immutableReferences where solc has them,
// without naming a field that older releases do not know.
var singleSourceOutputs = []string{"abi", metadataOutput, "evm.deployedBytecode"}

// standardInput is the part of solc's standard json input that wraps a single
// source.
type standardInput struct {
	Language string                    `json:"language"`
	Sources  map[string]standardSource `json:"sources"`
	Settings standardSettings          `json:"settings"`
}

type standardSource struct {
	Content string `json:"content"`
}

type standardSettings struct {
	Optimizer       optimizerSettings              `json:"optimizer"`
	EVMVersion      string                         `json:"evmVersion,omitempty"`
	OutputSelection map[string]map[string][]string `json:"outputSelection"`
}

type optimizerSettings struct {
	Enabled bool `json:"enabled"`
	// Runs is absent when the optimizer is off, so that a value the request
	// does not use cannot fail it.
	Runs *int `json:"runs,omitempty"`
}

// outputContract is one contract of solc's standard json output.
type outputContract struct {
	Abi json.RawMessage `json:"abi"`
	Evm struct {
		DeployedBytecode struct {
			Object              string                          `json:"object"`
			ImmutableReferences map[string][]ImmutableReference `json:"immutableReferences"`
		} `json:"deployedBytecode"`
	} `json:"evm"`
	Metadata string `json:"metadata"`
}

// versionRegex validates solc version strings (e.g., "0.8.20", "0.8.20+commit.a1b2c3d4")
var versionRegex = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(\+commit\.[0-9a-fA-F]+)?$`)

// solcWaitDelay bounds how long Wait lingers on solc's output pipes after the
// process was killed by a deadline, so a grandchild holding a pipe cannot
// delay the timeout error.
const solcWaitDelay = time.Second

// allowedEVMVersions lists the evmVersion values solc accepts. A value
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
	// now is the clock of the build list cache; nil means time.Now.
	now func() time.Time
	// downloadSlot holds one value while a download runs, so that concurrent
	// callers of one version fetch it once. A channel lets a waiting caller give
	// up; downloadSlotOnce makes it, which keeps the zero value usable.
	downloadSlot     chan struct{}
	downloadSlotOnce sync.Once
	// list is the last build index read. Only the holder of downloadSlot uses it.
	list buildList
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

	solcPath, err := s.ensureCompilerAvailable(ctx, opts.CompilerVersion)
	if err != nil {
		return nil, err
	}
	if err := s.validateSolcPath(solcPath); err != nil {
		return nil, err
	}

	// A single source is wrapped in standard json, so that both forms of a
	// request compile and are read the same way.
	input := []byte(opts.SourceCode)
	contractName := opts.ContractName
	requestedEVMVersion := opts.EVMVersion
	if s.isStandardJsonInput(opts.SourceCode) {
		// The input carries its own settings; opts.EVMVersion is not applied.
		requestedEVMVersion = inputEVMVersion(input)
		input = withMetadataSelected(input)
	} else {
		if input, err = singleSourceInput(opts); err != nil {
			return nil, err
		}
		// The requester does not know the file name chosen here.
		contractName = contractName[strings.LastIndex(contractName, contractNameSeparator)+1:]
	}

	output, err := s.runStandardJson(ctx, solcPath, input, opts)
	if err != nil {
		return nil, err
	}

	result, err := s.parseStandardJsonOutput(output, contractName)
	if err != nil {
		return nil, err
	}
	result.CompilerVersion = opts.CompilerVersion
	if result.EVMVersion == "" {
		result.EVMVersion = requestedEVMVersion
	}

	return result, nil
}

// singleSourceInput builds the standard json input of a single source.
func singleSourceInput(opts *CompilationOptions) ([]byte, error) {
	optimizer := optimizerSettings{Enabled: opts.OptimizationEnabled}
	if opts.OptimizationEnabled {
		optimizer.Runs = &opts.OptimizationRuns
	}
	input, err := json.Marshal(standardInput{
		Language: solidityLanguage,
		Sources:  map[string]standardSource{singleSourceFile: {Content: opts.SourceCode}},
		Settings: standardSettings{
			Optimizer:       optimizer,
			EVMVersion:      opts.EVMVersion,
			OutputSelection: map[string]map[string][]string{"*": {"*": singleSourceOutputs}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to build compiler input: %w", err)
	}
	return input, nil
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

// runStandardJson runs solc on a standard json input and returns its standard
// output. Warnings go to standard error and are left out of it. solcPath is
// absolute.
func (s *SolcCompiler) runStandardJson(ctx context.Context, solcPath string, input []byte, opts *CompilationOptions) ([]byte, error) {
	workDir, err := newWorkDir()
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	compileCtx, cancel := s.createCompilationContext(ctx, opts)
	defer cancel()

	cmd := exec.CommandContext(compileCtx, solcPath, "--standard-json")
	cmd.Dir = workDir // empty: sources come only from the input
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = solcWaitDelay

	output, err := cmd.Output()
	if err != nil {
		if compileCtx.Err() == context.DeadlineExceeded {
			return nil, ErrTimeout
		}
		// Compilation errors are in the output; a failed exit explains
		// itself on standard error.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("%w: %s", ErrCompilationFailed, exitErr.Stderr)
		}
		return nil, fmt.Errorf("%w: %w", ErrCompilationFailed, err)
	}

	return output, nil
}

// parseStandardJsonOutput parses the Standard JSON Output from solc
func (s *SolcCompiler) parseStandardJsonOutput(output []byte, contractName string) (*CompilationResult, error) {
	var jsonOutput struct {
		Errors []struct {
			Severity string `json:"severity"`
			Message  string `json:"message"`
		} `json:"errors"`
		Contracts map[string]map[string]outputContract `json:"contracts"`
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

	contract, err := selectContract(jsonOutput.Contracts, contractName)
	if err != nil {
		return nil, err
	}

	// The deployed (runtime) code is what a node returns for the address.
	settings := reportedSettings(contract.Metadata)
	return &CompilationResult{
		Bytecode:            contract.Evm.DeployedBytecode.Object,
		ABI:                 string(contract.Abi),
		Metadata:            contract.Metadata,
		MetadataAppended:    settings.metadataAppended,
		EVMVersion:          settings.evmVersion,
		ImmutableReferences: contract.Evm.DeployedBytecode.ImmutableReferences,
	}, nil
}

// selectContract picks the contract requested as "Name", "file.sol:Name" or
// "" from contracts, keyed by file and then name. Interfaces and abstract
// contracts have no runtime code, so they are never picked: there is nothing
// to compare with a deployed contract. A name found in several files is taken
// from the first of them in file order. Without a name the output must hold
// exactly one contract with runtime code.
func selectContract(contracts map[string]map[string]outputContract, requested string) (outputContract, error) {
	if len(contracts) == 0 {
		return outputContract{}, fmt.Errorf("%w: no contracts in compilation output", ErrContractNotFound)
	}

	var wantFile string
	wantName := requested
	if i := strings.LastIndex(requested, contractNameSeparator); i >= 0 {
		wantFile, wantName = requested[:i], requested[i+1:]
	}

	var (
		found      outputContract
		deployable []string
	)
	for _, file := range slices.Sorted(maps.Keys(contracts)) {
		for _, name := range slices.Sorted(maps.Keys(contracts[file])) {
			contract := contracts[file][name]
			if contract.Evm.DeployedBytecode.Object == "" {
				continue
			}
			if name == wantName && (wantFile == "" || file == wantFile) {
				return contract, nil
			}
			found = contract
			// Names alone are ambiguous when there is more than one file.
			if len(contracts) > 1 {
				name = file + contractNameSeparator + name
			}
			deployable = append(deployable, name)
		}
	}

	available := strings.Join(deployable, ", ")
	switch {
	case requested != "":
		return outputContract{}, fmt.Errorf("%w: %q, contracts with runtime code: %s", ErrContractNotFound, requested, available)
	case len(deployable) == 0:
		return outputContract{}, fmt.Errorf("%w: no contract with runtime code", ErrContractNotFound)
	case len(deployable) > 1:
		return outputContract{}, fmt.Errorf("%w: specify one of %s", ErrAmbiguousContract, available)
	}
	return found, nil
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

	// A standard json input carries its own settings; the other options
	// apply to a single source only.
	if s.isStandardJsonInput(opts.SourceCode) {
		return nil
	}

	if opts.OptimizationEnabled && opts.OptimizationRuns < 0 {
		return fmt.Errorf("%w: %d", ErrInvalidOptimizationRuns, opts.OptimizationRuns)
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

// NormalizeEVMVersion turns an EVM version as a client spells it into the
// spelling solc accepts, which is case sensitive. "default" becomes empty. An
// unknown value is returned for validation to refuse.
func NormalizeEVMVersion(evmVersion string) string {
	evmVersion = strings.TrimSpace(evmVersion)
	if strings.EqualFold(evmVersion, defaultEVMVersionName) {
		return ""
	}
	for known := range allowedEVMVersions {
		if strings.EqualFold(evmVersion, known) {
			return known
		}
	}
	return evmVersion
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

// ensureCompilerAvailable returns the absolute path of the compiler for
// version, downloading it if needed and allowed. It is absolute because solc
// runs in a directory of its own.
func (s *SolcCompiler) ensureCompilerAvailable(ctx context.Context, version string) (string, error) {
	permits, err := allowedBuilds(s.config.AllowedVersions, version)
	if err != nil {
		return "", err
	}

	path, err := s.findInstalled(version, permits)
	if listDecides(err) && s.config.AutoDownload {
		if path, err = s.install(ctx, version); err != nil {
			return "", fmt.Errorf("failed to download compiler: %w", err)
		}
	}
	if err != nil {
		return "", err
	}

	path, err = filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("%w: failed to resolve path: %w", ErrCompilerNotFound, err)
	}
	return path, nil
}

// newWorkDir creates the empty directory one solc run uses. The path is
// absolute even when TMPDIR is not, so that it means the same from inside the
// directory, where solc runs. The caller removes it.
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

// IsVersionAvailable reports whether a compiler for version is installed. It
// does not consult AllowedVersions.
func (s *SolcCompiler) IsVersionAvailable(version string) (bool, error) {
	_, err := s.findInstalled(version, permitAll)
	if errors.Is(err, ErrCompilerNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ListVersions returns the installed compiler versions in lexical order, each
// as its file names it. It does not consult AllowedVersions.
func (s *SolcCompiler) ListVersions() ([]string, error) {
	installed, err := s.installedVersions()
	if err != nil {
		return nil, err
	}
	versions := slices.AppendSeq(make([]string, 0, len(installed)), maps.Keys(installed))
	slices.Sort(versions)
	return versions, nil
}

// DownloadVersion downloads a specific compiler version.
//
// Only a version AllowedVersions permits is fetched. The binary is accepted
// only if its SHA-256 equals the value the host publishes in list.json beside
// it, it is within maxSolcBinaryBytes, and it is installed with an atomic
// rename so a failed or cancelled download leaves no executable behind.
// list.json and the binary share one origin, so this guards against corruption
// and substitution in transit, not against a compromised host. The file is
// named by the full version of the build. Nothing is downloaded if a permitted
// build for the version is installed, which also lets concurrent callers of one
// version fetch it once; if several are, the build list says which one is meant.
func (s *SolcCompiler) DownloadVersion(ctx context.Context, version string) error {
	if err := validateVersion(version); err != nil {
		return err
	}
	_, err := s.install(ctx, version)
	return err
}

// install returns the installed compiler for a validated version, downloading
// it first if there is none.
func (s *SolcCompiler) install(ctx context.Context, version string) (string, error) {
	permits, err := allowedBuilds(s.config.AllowedVersions, version)
	if err != nil {
		return "", err
	}

	dir, filePrefix, ext, err := solcPlatform()
	if err != nil {
		return "", err
	}

	baseURL := s.baseURL()
	if !strings.HasPrefix(baseURL, "https://") {
		return "", fmt.Errorf("%w: solc download url must use https", ErrInvalidVersion)
	}

	release, err := s.acquireDownload(ctx)
	if err != nil {
		return "", err
	}
	defer release()

	// Another caller may have installed it while this one waited.
	path, err := s.findInstalled(version, permits)
	if !listDecides(err) {
		return path, err
	}

	listURL := fmt.Sprintf("%s/%s/%s", baseURL, dir, solcListFile)
	build, err := s.lookupBuild(ctx, listURL, filePrefix, ext, version)
	if err != nil {
		return "", err
	}
	if err := permits(build.version); err != nil {
		return "", err
	}
	path, err = s.findInstalled(build.version, permits)
	if !errors.Is(err, ErrCompilerNotFound) {
		return path, err
	}

	binaryURL := fmt.Sprintf("%s/%s/%s", baseURL, dir, build.path)
	dest := s.getCompilerPath(build.version)
	if err := s.fetchAndInstall(ctx, binaryURL, build.sum, dest, build.version); err != nil {
		// The list may be what is out of date, so the next attempt reads it again.
		s.list = buildList{}
		return "", err
	}
	return dest, nil
}

// acquireDownload waits for the turn to download, or for ctx to end. The
// caller calls release when done.
func (s *SolcCompiler) acquireDownload(ctx context.Context) (release func(), err error) {
	s.downloadSlotOnce.Do(func() { s.downloadSlot = make(chan struct{}, 1) })

	// A free slot and a done context are both ready in the select below, so a
	// caller that already gave up is turned away first.
	if ctx.Err() == nil {
		select {
		case s.downloadSlot <- struct{}{}:
			return func() { <-s.downloadSlot }, nil
		case <-ctx.Done():
		}
	}
	return nil, fmt.Errorf("waiting to download compiler: %w", ctx.Err())
}

// solcPlatform returns the solc-bin directory, file prefix and extension of
// the running platform.
func solcPlatform() (dir, filePrefix, ext string, err error) {
	switch runtime.GOOS {
	case "linux":
		return "linux-amd64", "solc-linux-amd64", "", nil
	case "darwin":
		return "macosx-amd64", "solc-macosx-amd64", "", nil
	case windowsOS:
		return "windows-amd64", "solc-windows-amd64", windowsExeSuffix, nil
	default:
		return "", "", "", fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}
}

// solcBuild is one list.json entry resolved for download.
type solcBuild struct {
	path string
	// version is the full version the build's file name carries.
	version string
	sum     []byte
}

// listedBuild is one entry of list.json.
type listedBuild struct {
	Path       string `json:"path"`
	Version    string `json:"version"`
	Prerelease string `json:"prerelease"`
	SHA256     string `json:"sha256"`
}

// buildList is a build index as read from url at fetched.
type buildList struct {
	url     string
	fetched time.Time
	builds  []listedBuild
}

// listedBuilds returns the entries of the build index at listURL, reusing a
// successful read for solcListTTL. The caller holds the download slot.
func (s *SolcCompiler) listedBuilds(ctx context.Context, listURL string) ([]listedBuild, error) {
	now := s.clock()
	if s.list.url == listURL && now.Sub(s.list.fetched) < solcListTTL {
		return s.list.builds, nil
	}

	body, err := s.getBounded(ctx, listURL, s.listLimit())
	if err != nil {
		return nil, fmt.Errorf("failed to fetch solc build list: %w", err)
	}

	var list struct {
		Builds []listedBuild `json:"builds"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse solc build list: %w", err)
	}

	// An empty list is no list the host means to publish.
	if len(list.Builds) > 0 {
		s.list = buildList{url: listURL, fetched: now, builds: list.Builds}
	}
	return list.Builds, nil
}

// lookupBuild reads list.json and returns the build for version with its checksum.
func (s *SolcCompiler) lookupBuild(ctx context.Context, listURL, filePrefix, ext, version string) (*solcBuild, error) {
	builds, err := s.listedBuilds(ctx, listURL)
	if err != nil {
		return nil, err
	}

	pathPrefix := filePrefix + "-v"
	wantPath := pathPrefix + version + ext
	isFull := strings.Contains(version, commitMarker)
	for _, b := range builds {
		matches := strings.EqualFold(b.Path, wantPath)
		if !isFull {
			matches = b.Version == version && b.Prerelease == "" && strings.HasPrefix(b.Path, pathPrefix)
		}
		if !matches {
			continue
		}

		// The version becomes part of a file name and comes from the host, so
		// it is validated like a requested one.
		full, hasPrefix := strings.CutPrefix(b.Path, pathPrefix)
		full, hasSuffix := strings.CutSuffix(full, ext)
		release, _, _ := strings.Cut(full, commitMarker)
		wantRelease, _, _ := strings.Cut(version, commitMarker)
		if !hasPrefix || !hasSuffix || !versionRegex.MatchString(full) || release != wantRelease {
			return nil, fmt.Errorf("%w: build list has path %q for %s", ErrInvalidVersion, b.Path, version)
		}

		sum, err := hex.DecodeString(strings.TrimPrefix(b.SHA256, "0x"))
		if err != nil || len(sum) != sha256.Size {
			return nil, fmt.Errorf("%w: build list has an invalid sha256 for %s", ErrChecksumMismatch, b.Path)
		}
		return &solcBuild{path: b.Path, version: full, sum: sum}, nil
	}

	return nil, fmt.Errorf("%w: %s", ErrVersionNotListed, version)
}

// clock returns the current time, honoring the test override.
func (s *SolcCompiler) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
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
	tmp, err := os.CreateTemp(s.config.BinDir, "."+solcFilePrefix+version+".tmp-*")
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

// getCompilerPath returns the path a compiler of this version is installed at
func (s *SolcCompiler) getCompilerPath(version string) string {
	return filepath.Join(s.config.BinDir, solcFilePrefix+version+exeSuffix())
}
