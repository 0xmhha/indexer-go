package verifier

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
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

	// CompareBytecode compares deployed and compiled bytecode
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

	// AllowMetadataVariance allows metadata hash differences in bytecode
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
	match, err := v.CompareBytecodeWithImmutables(deployedBytecode, compileResult.Bytecode, compileResult.ImmutableReferences)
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

// CompareBytecodeWithImmutables compares bytecode accounting for immutable variable differences
// Immutable variables are embedded directly into bytecode at deployment, causing differences
// between compiled and deployed bytecode at specific positions.
func (v *ContractVerifier) CompareBytecodeWithImmutables(deployed, compiled string, immutableRefs map[string][]compiler.ImmutableReference) (bool, error) {
	deployed = strings.TrimPrefix(deployed, "0x")
	compiled = strings.TrimPrefix(compiled, "0x")

	// Direct comparison first
	if deployed == compiled {
		return true, nil
	}

	// Strip metadata from both
	deployedWithoutMeta := v.stripMetadata(deployed)
	compiledWithoutMeta := v.stripMetadata(compiled)

	// Without immutable references only the metadata may differ
	if len(immutableRefs) == 0 {
		return v.compareBytecodeWithoutMetadata(deployed, compiled)
	}

	// Mask immutable positions in both bytecodes
	// Note: positions are in bytes, but bytecode string is hex (2 chars per byte)
	deployedMasked := v.maskImmutablePositions(deployedWithoutMeta, immutableRefs)
	compiledMasked := v.maskImmutablePositions(compiledWithoutMeta, immutableRefs)

	// Compare masked bytecodes
	if deployedMasked == compiledMasked {
		return true, nil
	}

	// Anything else is a mismatch. There is no fuzzy fallback: a near match
	// could hide a changed permission check or a changed constant.
	return false, nil
}

// maskImmutablePositions replaces immutable variable positions with placeholder characters
// This allows comparing bytecode that differs only in immutable values
func (v *ContractVerifier) maskImmutablePositions(bytecode string, immutableRefs map[string][]compiler.ImmutableReference) string {
	if len(immutableRefs) == 0 {
		return bytecode
	}

	// Convert bytecode string to byte slice for manipulation
	masked := []byte(bytecode)

	// Collect all positions to mask
	for _, refs := range immutableRefs {
		for _, ref := range refs {
			// Convert byte position to hex string position (multiply by 2)
			startHex := ref.Start * 2
			lengthHex := ref.Length * 2
			endHex := startHex + lengthHex

			// Ensure we don't go out of bounds
			if endHex > len(masked) {
				endHex = len(masked)
			}
			if startHex >= len(masked) {
				continue
			}

			// Replace immutable positions with 'XX' pattern (represents masked bytes)
			for i := startHex; i < endHex; i++ {
				masked[i] = 'X'
			}
		}
	}

	return string(masked)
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

// Metadata layout constants. Solidity appends a CBOR map to the runtime
// bytecode, followed by the map's length as 2 big-endian bytes.
const (
	metadataLengthBytes = 2
	cborMapBase         = 0xa0 // major type 5, count in the low 5 bits
	cborMapMaxEntries   = 5
	cborTextBase        = 0x60 // major type 3, short length in the low 5 bits
	cborBytesBase       = 0x40 // major type 2, short length in the low 5 bits
	cborMajorMask       = 0xe0
	cborShortLenMask    = 0x1f
	cborShortLenMax     = 23
	cborBytesLen1       = 0x58 // byte string with a 1-byte length
	cborFalse           = 0xf4
	cborTrue            = 0xf5
)

// metadataKeys are the keys solc writes in the metadata map.
var metadataKeys = map[string]bool{
	"ipfs": true, "bzzr0": true, "bzzr1": true, "solc": true, "experimental": true,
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

// validSolcMetadata reports whether b is exactly one CBOR map of solc
// metadata entries: short text keys from metadataKeys with byte string,
// text string or boolean values.
func validSolcMetadata(b []byte) bool {
	if len(b) == 0 || b[0]&cborMajorMask != cborMapBase {
		return false
	}
	entries := int(b[0] - cborMapBase)
	if entries < 1 || entries > cborMapMaxEntries {
		return false
	}
	i := 1
	for e := 0; e < entries; e++ {
		key, next, ok := cborShortString(b, i, cborTextBase)
		if !ok || !metadataKeys[string(key)] {
			return false
		}
		i = next
		if i >= len(b) {
			return false
		}
		switch head := b[i]; {
		case head == cborTrue || head == cborFalse:
			i++
		case head == cborBytesLen1:
			if i+1 >= len(b) {
				return false
			}
			end := i + 2 + int(b[i+1])
			if end > len(b) {
				return false
			}
			i = end
		default:
			base := byte(cborBytesBase)
			if head&cborMajorMask == cborTextBase {
				base = cborTextBase
			}
			_, next, ok := cborShortString(b, i, base)
			if !ok {
				return false
			}
			i = next
		}
	}
	return i == len(b)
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
