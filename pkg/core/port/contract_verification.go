package port

import (
	"context"
	"time"

	"github.com/ethereum/go-ethereum/common"
)

// MatchGrade says what a verification record rests on.
type MatchGrade string

const (
	// MatchGradeExact is deployed code that agrees with the compiled code and
	// whose metadata carries the same source hash.
	MatchGradeExact MatchGrade = "exact"
	// MatchGradePartial is code that agrees without a source hash that says the
	// sources are the same: the hash differs or there is none.
	MatchGradePartial MatchGrade = "partial"
	// MatchGradeSystem is a record registered for a system contract without a
	// comparison of code.
	MatchGradeSystem MatchGrade = "system"

	// matchGradeUnknown is how the APIs name the empty grade.
	matchGradeUnknown = "unknown"
)

// APIValue is the grade as the APIs report it. A record stored before grades
// were kept has none and reads as "unknown".
func (g MatchGrade) APIValue() string {
	if g == "" {
		return matchGradeUnknown
	}
	return string(g)
}

// ContractVerification represents verified contract source code information
type ContractVerification struct {
	// Address is the contract address
	Address common.Address
	// IsVerified indicates if the contract is verified
	IsVerified bool
	// Name is the contract name
	Name string
	// CompilerVersion is the Solidity compiler version used
	CompilerVersion string
	// OptimizationEnabled indicates if optimization was enabled
	OptimizationEnabled bool
	// OptimizationRuns is the number of optimization runs
	OptimizationRuns int
	// SourceCode is the contract source code
	SourceCode string
	// ABI is the contract ABI as JSON string
	ABI string
	// ConstructorArguments are the constructor arguments (hex encoded)
	ConstructorArguments string
	// VerifiedAt is the verification timestamp
	VerifiedAt time.Time
	// LicenseType is the contract license (e.g., "MIT", "Apache-2.0")
	LicenseType string
	// MatchGrade is what the record rests on. Empty in records stored before it
	// was kept.
	MatchGrade MatchGrade
	// EVMVersion is the EVM version the source was compiled for. Empty when
	// neither the compiler nor the request named one, and in records stored
	// before it was kept.
	EVMVersion string
	// Immutables are the values of the contract's immutable variables as read
	// from the deployed code at verification, ordered by first position. The
	// match does not vouch for them. Empty when the compiler reported an empty
	// set of immutables; nil when the values were not recorded: no set in the
	// compiler output, or a record stored before they were kept.
	Immutables []ImmutableValue `json:",omitzero"`
}

// ImmutableValue is one immutable variable of a verified contract.
type ImmutableValue struct {
	// ID is what the compiler calls the variable: its AST node id,
	// "library_deploy_address" for the address a library holds of itself, or
	// in Yul code a name the source chose.
	ID string
	// Value is the 0x-prefixed hex of the deployed bytes at each position.
	Value string
	// Positions are where the deployed code holds the value, in code order.
	Positions []ImmutablePosition
}

// ImmutablePosition is a byte range of deployed code.
type ImmutablePosition struct {
	Start  int
	Length int
}

// ContractVerificationReader provides read access to contract verification data
type ContractVerificationReader interface {
	// GetContractVerification returns verification data for a contract
	GetContractVerification(ctx context.Context, address common.Address) (*ContractVerification, error)

	// IsContractVerified checks if a contract is verified
	IsContractVerified(ctx context.Context, address common.Address) (bool, error)

	// ListVerifiedContracts returns one page of the verified contract
	// addresses, in the order they were verified (see Page).
	ListVerifiedContracts(ctx context.Context, page Page) ([]common.Address, string, error)

	// CountVerifiedContracts returns the total number of verified contracts
	CountVerifiedContracts(ctx context.Context) (int, error)
}

// ContractVerificationWriter provides write access to contract verification data
type ContractVerificationWriter interface {
	// SetContractVerification stores contract verification data
	SetContractVerification(ctx context.Context, verification *ContractVerification) error

	// DeleteContractVerification removes contract verification data
	DeleteContractVerification(ctx context.Context, address common.Address) error
}
