package verifier

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

// Common errors
var (
	// ErrBytecodeMismatch is returned when deployed and compiled bytecode don't match
	ErrBytecodeMismatch = errors.New("bytecode mismatch")

	// ErrNoDeployedCode is returned when no code is deployed at the address
	ErrNoDeployedCode = errors.New("no deployed code at address")

	// ErrInvalidConstructorArgs is returned when constructor arguments are invalid
	ErrInvalidConstructorArgs = errors.New("invalid constructor arguments")

	// ErrInvalidImmutableReference is returned when the compiler reports an
	// immutable position that is not inside the compiled code. It tells a
	// broken compiler output apart from source that does not match.
	ErrInvalidImmutableReference = errors.New("invalid immutable reference")
)

// VerificationRequest represents a contract verification request
type VerificationRequest struct {
	// Address is the contract address to verify
	Address common.Address
	// SourceCode is the Solidity source code
	SourceCode string
	// CompilerVersion is the Solidity compiler version
	CompilerVersion string
	// ContractName is the name of the contract (required for multiple contracts)
	ContractName string
	// OptimizationEnabled indicates if optimization was enabled
	OptimizationEnabled bool
	// OptimizationRuns is the number of optimization runs
	OptimizationRuns int
	// EVMVersion is the target EVM version
	EVMVersion string
	// ConstructorArguments are the constructor arguments (hex encoded, without 0x)
	ConstructorArguments string
	// LicenseType is the contract license
	LicenseType string
}

// VerificationResult represents the result of a verification attempt
type VerificationResult struct {
	// Success indicates if verification succeeded
	Success bool
	// CompiledBytecode is the compiled bytecode
	CompiledBytecode string
	// DeployedBytecode is the deployed bytecode
	DeployedBytecode string
	// ABI is the contract ABI
	ABI string
	// Metadata is the contract metadata
	Metadata string
	// Error is the verification error if any
	Error error
}

// Verifier provides contract source code verification
type Verifier interface {
	// Verify verifies a contract's source code
	Verify(ctx context.Context, req *VerificationRequest) (*VerificationResult, error)

	// GetDeployedBytecode retrieves the deployed bytecode for an address
	GetDeployedBytecode(ctx context.Context, address common.Address) (string, error)

	// CompareBytecode compares deployed and compiled bytecode. It is for code
	// that ends with appended metadata; Verify does not use it.
	CompareBytecode(deployed, compiled, constructorArgs string) (bool, error)

	// Close releases verifier resources
	Close() error
}

// Config holds verifier configuration
type Config struct {
	// Compiler is the Solidity compiler instance
	Compiler compiler.Compiler

	// EthClient is the Ethereum client for fetching deployed bytecode
	EthClient *ethclient.Client

	// AllowMetadataVariance allows metadata hash differences in
	// CompareBytecode. Verify does not read it: it always ignores the metadata
	// the compiler appended, through CompareBytecodeWithImmutables.
	AllowMetadataVariance bool
}

// DefaultConfig returns a default verifier configuration
func DefaultConfig(compiler compiler.Compiler, ethClient *ethclient.Client) *Config {
	return &Config{
		Compiler:              compiler,
		EthClient:             ethClient,
		AllowMetadataVariance: true,
	}
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if c.Compiler == nil {
		return fmt.Errorf("compiler cannot be nil")
	}
	if c.EthClient == nil {
		return fmt.Errorf("eth client cannot be nil")
	}
	return nil
}

// ContractVerifier implements the Verifier interface
type ContractVerifier struct {
	config *Config
}

// NewContractVerifier creates a new contract verifier instance
func NewContractVerifier(config *Config) (*ContractVerifier, error) {
	if config == nil {
		return nil, fmt.Errorf("config cannot be nil")
	}

	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return &ContractVerifier{
		config: config,
	}, nil
}

// Verify verifies a contract's source code
func (v *ContractVerifier) Verify(ctx context.Context, req *VerificationRequest) (*VerificationResult, error) {
	if req == nil {
		return nil, fmt.Errorf("request cannot be nil")
	}

	result := &VerificationResult{
		Success: false,
	}

	// Get deployed bytecode
	deployedBytecode, err := v.GetDeployedBytecode(ctx, req.Address)
	if err != nil {
		result.Error = err
		return result, err
	}

	if deployedBytecode == "" || deployedBytecode == "0x" {
		result.Error = ErrNoDeployedCode
		return result, ErrNoDeployedCode
	}

	result.DeployedBytecode = deployedBytecode

	// Compile source code
	compileOpts := &compiler.CompilationOptions{
		SourceCode:          req.SourceCode,
		CompilerVersion:     req.CompilerVersion,
		ContractName:        req.ContractName,
		OptimizationEnabled: req.OptimizationEnabled,
		OptimizationRuns:    req.OptimizationRuns,
		EVMVersion:          req.EVMVersion,
		Timeout:             ctx,
	}

	compileResult, err := v.config.Compiler.Compile(ctx, compileOpts)
	if err != nil {
		result.Error = fmt.Errorf("compilation failed: %w", err)
		return result, result.Error
	}

	result.CompiledBytecode = compileResult.Bytecode
	result.ABI = compileResult.ABI
	result.Metadata = compileResult.Metadata

	// Compare bytecode with immutable references support
	match, err := v.CompareBytecodeWithImmutables(deployedBytecode, compileResult)
	if err != nil {
		result.Error = err
		return result, err
	}

	if !match {
		result.Error = ErrBytecodeMismatch
		return result, ErrBytecodeMismatch
	}

	result.Success = true
	return result, nil
}

// GetDeployedBytecode retrieves the deployed bytecode for an address
func (v *ContractVerifier) GetDeployedBytecode(ctx context.Context, address common.Address) (string, error) {
	code, err := v.config.EthClient.CodeAt(ctx, address, nil)
	if err != nil {
		return "", fmt.Errorf("failed to get code: %w", err)
	}

	return hex.EncodeToString(code), nil
}

// CompareBytecode compares deployed and compiled bytecode
// Note: eth_getCode returns runtime bytecode, which does NOT include constructor arguments.
// Constructor arguments are only in creation bytecode (deployment transaction).
// Therefore, we compare runtime bytecode directly without removing constructor args.
//
// It cannot tell whether the compiler appended metadata, so with
// AllowMetadataVariance it is only for code that does end with it. Use
// CompareBytecodeWithImmutables with a compilation result otherwise.
func (v *ContractVerifier) CompareBytecode(deployed, compiled, constructorArgs string) (bool, error) {
	// Remove 0x prefix if present
	deployed = strings.TrimPrefix(deployed, "0x")
	compiled = strings.TrimPrefix(compiled, "0x")
	// Note: constructorArgs is not used for runtime bytecode comparison
	// It's kept in the signature for API compatibility

	// Direct comparison
	if deployed == compiled {
		return true, nil
	}

	// If metadata variance is allowed, try comparing without metadata
	if v.config.AllowMetadataVariance {
		return v.compareBytecodeWithoutMetadata(deployed, compiled)
	}

	return false, nil
}

// CompareBytecodeWithImmutables compares deployed bytecode with a compilation,
// accounting for immutable variable differences: immutable values are written
// into the code at deployment, so deployed and compiled code differ at those
// positions.
//
// Identical code matches. Otherwise the metadata is ignored if the compiler
// appended it, and with immutable references the listed bytes are ignored too.
// It returns ErrInvalidImmutableReference when a reference is empty or not
// inside the compared code. References are looked at only when both codes are
// whole bytes and equally long; anything else is a mismatch.
func (v *ContractVerifier) CompareBytecodeWithImmutables(deployed string, compiled *compiler.CompilationResult) (bool, error) {
	deployed = strings.TrimPrefix(deployed, "0x")
	compiledCode := strings.TrimPrefix(compiled.Bytecode, "0x")
	immutableRefs := compiled.ImmutableReferences

	// Direct comparison first
	if deployed == compiledCode {
		return true, nil
	}

	// What is compared: without appended metadata, or else the whole code,
	// whose end is then the contract's own even when it looks like metadata.
	comparedDeployed, comparedCompiled := deployed, compiledCode
	if compiled.MetadataAppended {
		comparedDeployed, comparedCompiled = v.stripMetadata(deployed), v.stripMetadata(compiledCode)
	}

	// Without immutable references the compared code must be equal
	if len(immutableRefs) == 0 {
		return comparedDeployed == comparedCompiled, nil
	}

	// Positions count bytes, so they mean nothing in half a byte.
	if len(deployed)%hexCharsPerByte != 0 || len(compiledCode)%hexCharsPerByte != 0 {
		return false, nil
	}

	// Checked before the positions: code of another length is other code,
	// not a broken reference.
	if len(comparedDeployed) != len(comparedCompiled) {
		return false, nil
	}

	deployedMasked, err := v.maskImmutablePositions(comparedDeployed, immutableRefs)
	if err != nil {
		return false, fmt.Errorf("mask immutable values: %w", err)
	}
	compiledMasked, err := v.maskImmutablePositions(comparedCompiled, immutableRefs)
	if err != nil {
		return false, fmt.Errorf("mask immutable values: %w", err)
	}

	// Anything else is a mismatch. There is no fuzzy fallback: a near match
	// could hide a changed permission check or a changed constant.
	return deployedMasked == compiledMasked, nil
}

// maskImmutablePositions replaces the immutable variable positions in hex
// bytecode with a placeholder, so that code differing only in immutable values
// compares equal. Every position is checked before any is replaced: a position
// outside the code gives ErrInvalidImmutableReference.
func (v *ContractVerifier) maskImmutablePositions(bytecode string, immutableRefs map[string][]compiler.ImmutableReference) (string, error) {
	codeLen := len(bytecode) / hexCharsPerByte
	// Sorted so that the same input always reports the same reference.
	ids := slices.Sorted(maps.Keys(immutableRefs))
	for _, id := range ids {
		for _, ref := range immutableRefs[id] {
			// Subtracting cannot overflow where adding start and length can.
			if ref.Start < 0 || ref.Length <= 0 || ref.Start > codeLen-ref.Length {
				return "", fmt.Errorf("%w: id %q, start %d, length %d, code length %d",
					ErrInvalidImmutableReference, id, ref.Start, ref.Length, codeLen)
			}
		}
	}

	masked := []byte(bytecode)
	for _, id := range ids {
		for _, ref := range immutableRefs[id] {
			start := ref.Start * hexCharsPerByte
			end := start + ref.Length*hexCharsPerByte
			for i := start; i < end; i++ {
				masked[i] = maskChar
			}
		}
	}
	return string(masked), nil
}

// compareBytecodeWithoutMetadata compares bytecode ignoring metadata hash
// Solidity appends metadata at the end of bytecode with the pattern:
// 0xa165627a7a72305820{32-byte-hash}0029
// or for newer versions:
// 0xa264697066735822{32-byte-hash}64736f6c63{version}
func (v *ContractVerifier) compareBytecodeWithoutMetadata(deployed, compiled string) (bool, error) {
	// Find metadata marker in deployed bytecode
	deployedWithoutMeta := v.stripMetadata(deployed)
	compiledWithoutMeta := v.stripMetadata(compiled)

	// Compare bytecode without metadata
	if deployedWithoutMeta == compiledWithoutMeta {
		return true, nil
	}

	return false, nil
}

const (
	hexCharsPerByte = 2
	// maskChar is not a hex digit, so masked bytes never equal real code.
	maskChar = 'X'
)

// Metadata layout constants. Solidity appends a CBOR map to the runtime
// bytecode, followed by the map's length as 2 big-endian bytes.
const (
	metadataLengthBytes = 2
	cborMapBase         = 0xa0 // major type 5, count in the low 5 bits
	cborMapMaxEntries   = 3    // one hash, solc and experimental
	cborTextBase        = 0x60 // major type 3, short length in the low 5 bits
	cborBytesBase       = 0x40 // major type 2, short length in the low 5 bits
	cborMajorMask       = 0xe0
	cborShortLenMask    = 0x1f
	cborShortLenMax     = 23
	cborBytesLen1       = 0x58 // byte string with a 1-byte length
	cborFalse           = 0xf4
	cborTrue            = 0xf5
)

// Value lengths solc writes in the metadata map.
const (
	ipfsHashLen    = 34 // multihash: 2-byte prefix and a SHA-256 digest
	swarmHashLen   = 32
	solcVersionLen = 3 // major, minor, patch
)

type cborKind int

const (
	cborKindBytes cborKind = iota + 1
	cborKindText
	cborKindBool
)

// cborValue is one decoded metadata value: its type and, for strings, the
// length of its content.
type cborValue struct {
	kind   cborKind
	length int
}

// metadataRule says what solc writes under one key of the metadata map.
type metadataRule struct {
	// sourceHash marks the keys that carry the hash of the metadata file.
	// solc writes at most one of them (none with bytecodeHash "none").
	sourceHash bool
	accepts    func(cborValue) bool
}

func bytesOfLen(n int) func(cborValue) bool {
	return func(v cborValue) bool { return v.kind == cborKindBytes && v.length == n }
}

// metadataRules are the keys solc writes in the metadata map.
var metadataRules = map[string]metadataRule{
	"ipfs":  {sourceHash: true, accepts: bytesOfLen(ipfsHashLen)},
	"bzzr0": {sourceHash: true, accepts: bytesOfLen(swarmHashLen)},
	"bzzr1": {sourceHash: true, accepts: bytesOfLen(swarmHashLen)},
	// Builds that are not releases write the version as text.
	"solc": {accepts: func(v cborValue) bool {
		return v.kind == cborKindText || bytesOfLen(solcVersionLen)(v)
	}},
	"experimental": {accepts: func(v cborValue) bool { return v.kind == cborKindBool }},
}

// stripMetadata removes the metadata solc appends to bytecode. The blob is
// located by the length in the last two bytes and must parse as a solc
// metadata map that fills exactly that length. Anything else (no metadata,
// a wrong length, bytes after the blob) leaves the bytecode unchanged, so a
// comparison against it needs an exact match.
func (v *ContractVerifier) stripMetadata(bytecode string) string {
	if idx, ok := metadataStart(bytecode); ok {
		return bytecode[:idx]
	}
	return bytecode
}

// metadataStart returns the hex index where the metadata blob starts.
func metadataStart(bytecode string) (int, bool) {
	lenHex := metadataLengthBytes * 2
	if len(bytecode) < lenHex || len(bytecode)%2 != 0 {
		return 0, false
	}
	lengthBytes, err := hex.DecodeString(bytecode[len(bytecode)-lenHex:])
	if err != nil {
		return 0, false
	}
	n := int(binary.BigEndian.Uint16(lengthBytes))
	start := len(bytecode) - lenHex - n*2
	if n == 0 || start < 0 {
		return 0, false
	}
	blob, err := hex.DecodeString(bytecode[start : len(bytecode)-lenHex])
	if err != nil || !validSolcMetadata(blob) {
		return 0, false
	}
	return start, true
}

// validSolcMetadata reports whether b is exactly one CBOR map that solc
// could have written: keys from metadataRules, each once, at most one source
// hash, and every value matching the rule of its key.
func validSolcMetadata(b []byte) bool {
	if len(b) == 0 || b[0]&cborMajorMask != cborMapBase {
		return false
	}
	entries := int(b[0] - cborMapBase)
	if entries < 1 || entries > cborMapMaxEntries {
		return false
	}
	seen := make(map[string]bool, entries)
	hasSourceHash := false
	i := 1
	for e := 0; e < entries; e++ {
		key, next, ok := cborShortString(b, i, cborTextBase)
		if !ok {
			return false
		}
		rule, known := metadataRules[string(key)]
		if !known || seen[string(key)] || (rule.sourceHash && hasSourceHash) {
			return false
		}
		seen[string(key)] = true
		hasSourceHash = hasSourceHash || rule.sourceHash

		value, next, ok := cborReadValue(b, next)
		if !ok || !rule.accepts(value) {
			return false
		}
		i = next
	}
	return i == len(b)
}

// cborReadValue reads the value at i, of one of the types solc writes (byte
// string, short text string or boolean), and returns the next index.
func cborReadValue(b []byte, i int) (cborValue, int, bool) {
	if i >= len(b) {
		return cborValue{}, 0, false
	}
	switch head := b[i]; {
	case head == cborTrue || head == cborFalse:
		return cborValue{kind: cborKindBool}, i + 1, true
	case head == cborBytesLen1:
		if i+1 >= len(b) {
			return cborValue{}, 0, false
		}
		n := int(b[i+1])
		end := i + 2 + n
		if end > len(b) {
			return cborValue{}, 0, false
		}
		return cborValue{kind: cborKindBytes, length: n}, end, true
	case head&cborMajorMask == cborTextBase:
		s, next, ok := cborShortString(b, i, cborTextBase)
		return cborValue{kind: cborKindText, length: len(s)}, next, ok
	default:
		s, next, ok := cborShortString(b, i, cborBytesBase)
		return cborValue{kind: cborKindBytes, length: len(s)}, next, ok
	}
}

// cborShortString reads a string of the given major type base whose length
// fits the head byte, returning its content and the next index.
func cborShortString(b []byte, i int, base byte) ([]byte, int, bool) {
	if i >= len(b) || b[i]&cborMajorMask != base&cborMajorMask {
		return nil, 0, false
	}
	n := int(b[i] & cborShortLenMask)
	if n > cborShortLenMax || i+1+n > len(b) {
		return nil, 0, false
	}
	return b[i+1 : i+1+n], i + 1 + n, true
}

// Close releases verifier resources
func (v *ContractVerifier) Close() error {
	if v.config.Compiler != nil {
		return v.config.Compiler.Close()
	}
	return nil
}
