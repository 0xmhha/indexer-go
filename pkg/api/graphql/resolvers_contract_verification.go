package graphql

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"go.uber.org/zap"
)

// verificationParams holds the parameters for contract verification
type verificationParams struct {
	addressStr           string
	sourceCode           string
	compilerVersion      string
	optimizationEnabled  bool
	optimizationRuns     int
	constructorArguments string
	contractName         string
	licenseType          string
}

// ContractVerificationResponse represents the GraphQL response for contract verification
type ContractVerificationResponse struct {
	Address              string `json:"address"`
	IsVerified           bool   `json:"isVerified"`
	Name                 string `json:"name,omitempty"`
	CompilerVersion      string `json:"compilerVersion,omitempty"`
	OptimizationEnabled  bool   `json:"optimizationEnabled,omitempty"`
	OptimizationRuns     int    `json:"optimizationRuns,omitempty"`
	SourceCode           string `json:"sourceCode,omitempty"`
	ABI                  string `json:"abi,omitempty"`
	ConstructorArguments string `json:"constructorArguments,omitempty"`
	VerifiedAt           string `json:"verifiedAt,omitempty"`
	LicenseType          string `json:"licenseType,omitempty"`
	// MatchGrade is nil, and so null, for a contract that is not verified.
	MatchGrade *string `json:"matchGrade,omitempty"`
	// Immutables is null when not recorded and empty when there are none.
	Immutables []port.ImmutableValue `json:"immutables"`
}

// resolveContractVerification handles the contractVerification query
func (s *Schema) resolveContractVerification(params graphql.ResolveParams) (interface{}, error) {
	ctx := params.Context

	// Extract address parameter
	addressStr, ok := params.Args["address"].(string)
	if !ok || addressStr == "" {
		return nil, fmt.Errorf("address is required")
	}

	// Validate address
	if !common.IsHexAddress(addressStr) {
		return nil, fmt.Errorf("invalid address format")
	}

	address := common.HexToAddress(addressStr)

	verificationReader := s.storage

	// Get contract verification data
	verification, err := verificationReader.GetContractVerification(ctx, address)
	if err != nil {
		if err == port.ErrNotFound {
			// Return unverified contract result
			return &ContractVerificationResponse{
				Address:    address.Hex(),
				IsVerified: false,
			}, nil
		}
		s.logger.Error("failed to get contract verification",
			zap.String("address", address.Hex()),
			zap.Error(err))
		return nil, err
	}

	// Convert to GraphQL format
	return toVerificationResponse(verification), nil
}

// resolveVerifyContract handles the verifyContract mutation
func (s *Schema) resolveVerifyContract(params graphql.ResolveParams) (interface{}, error) {
	ctx := params.Context

	// Extract and validate parameters
	vParams, err := extractVerificationParams(params)
	if err != nil {
		return nil, err
	}

	address, err := validateVerificationInputs(vParams.addressStr)
	if err != nil {
		return nil, err
	}

	// Check verifier availability
	if s.verification == nil || !s.verification.Configured() {
		return nil, verification.ErrNotConfigured
	}

	record, err := s.verifyNow(ctx, verification.Normalize(buildVerificationRequest(vParams, address)))
	if err != nil {
		return nil, err
	}

	s.logger.Info("contract verified successfully",
		zap.String("address", address.Hex()),
		zap.String("compiler", record.CompilerVersion))

	// Return verification result
	return toVerificationResponse(record), nil
}

// verifyNow runs one verification while the client waits, within the request's
// time budget.
func (s *Schema) verifyNow(ctx context.Context, req verifier.VerificationRequest) (*port.ContractVerification, error) {
	slot, err := s.verification.Reserve(ctx, req.Address)
	if err != nil {
		return nil, s.verificationFailure(req.Address, err)
	}
	defer slot.Release()

	budget := verifyBudgetFrom(ctx, s.verificationTimeout)
	bounded, cancel := budget.bound(ctx)
	defer cancel()

	var record *port.ContractVerification
	work, err := slot.Start(bounded)
	if err == nil {
		record, err = s.verification.Compile(work, req)
	}
	if err != nil {
		// A store that failed may or may not have stored the record.
		var storeErr *verification.StoreError
		if errors.Is(bounded.Err(), context.DeadlineExceeded) && ctx.Err() == nil && !errors.As(err, &storeErr) {
			err = verificationTimeoutError{limit: budget.limit}
		}
		return nil, s.verificationFailure(req.Address, err)
	}
	return record, nil
}

// extractVerificationParams extracts and validates parameters from GraphQL params
func extractVerificationParams(params graphql.ResolveParams) (*verificationParams, error) {
	// Extract required parameters
	addressStr, ok := params.Args["address"].(string)
	if !ok || addressStr == "" {
		return nil, fmt.Errorf("address is required")
	}

	sourceCode, ok := params.Args["sourceCode"].(string)
	if !ok || sourceCode == "" {
		return nil, fmt.Errorf("sourceCode is required")
	}

	compilerVersion, ok := params.Args["compilerVersion"].(string)
	if !ok || compilerVersion == "" {
		return nil, fmt.Errorf("compilerVersion is required")
	}

	optimizationEnabled, ok := params.Args["optimizationEnabled"].(bool)
	if !ok {
		optimizationEnabled = false
	}

	// Extract optional parameters
	optimizationRuns := DefaultOptimizationRuns
	// An omitted argument takes the default; a given one, 0 included, is
	// taken as the Etherscan API takes runs.
	if runs, ok := params.Args["optimizationRuns"].(int); ok {
		optimizationRuns = runs
	}

	constructorArguments := ""
	if args, ok := params.Args["constructorArguments"].(string); ok {
		constructorArguments = args
	}

	contractName := ""
	if name, ok := params.Args["contractName"].(string); ok {
		contractName = name
	}

	licenseType := ""
	if license, ok := params.Args["licenseType"].(string); ok {
		licenseType = license
	}

	return &verificationParams{
		addressStr:           addressStr,
		sourceCode:           sourceCode,
		compilerVersion:      compilerVersion,
		optimizationEnabled:  optimizationEnabled,
		optimizationRuns:     optimizationRuns,
		constructorArguments: constructorArguments,
		contractName:         contractName,
		licenseType:          licenseType,
	}, nil
}

// validateVerificationInputs validates the address format
func validateVerificationInputs(addressStr string) (common.Address, error) {
	if !common.IsHexAddress(addressStr) {
		return common.Address{}, fmt.Errorf("invalid address format")
	}
	return common.HexToAddress(addressStr), nil
}

// buildVerificationRequest creates a verification request from parameters
func buildVerificationRequest(vParams *verificationParams, address common.Address) verifier.VerificationRequest {
	return verifier.VerificationRequest{
		Address:              address,
		SourceCode:           vParams.sourceCode,
		CompilerVersion:      vParams.compilerVersion,
		ContractName:         vParams.contractName,
		OptimizationEnabled:  vParams.optimizationEnabled,
		OptimizationRuns:     vParams.optimizationRuns,
		ConstructorArguments: vParams.constructorArguments,
		LicenseType:          vParams.licenseType,
	}
}

// verificationFailure logs a failed verification and returns it as the client
// reads it. A refusal with a code is returned unwrapped: graphql-go serves
// extensions only of the error the resolver returns.
func (s *Schema) verificationFailure(address common.Address, err error) error {
	var (
		verifyErr *verification.VerifyError
		mismatch  *verification.MismatchError
		storeErr  *verification.StoreError
		checkErr  *verification.CheckError
		timeout   verificationTimeoutError
	)
	fields := []zap.Field{zap.String("address", address.Hex()), zap.Error(verification.LogError(err))}
	switch {
	case errors.Is(err, verification.ErrAlreadyVerified):
		return verificationRefusal{err, codeAlreadyVerified}
	case errors.Is(err, verification.ErrAlreadyPending):
		return verificationRefusal{err, codeAlreadyPending}
	case errors.Is(err, verification.ErrTooManyPending):
		return verificationRefusal{err, codeTooManyPending}
	case errors.As(err, &timeout):
		s.logger.Warn("contract verification took too long", fields...)
	case errors.As(err, &mismatch):
		s.logger.Warn("contract verification unsuccessful", fields...)
	case errors.As(err, &verifyErr):
		s.logger.Error("contract verification failed", fields...)
	case errors.As(err, &storeErr):
		s.logger.Error("failed to store contract verification", fields...)
	case errors.As(err, &checkErr):
		s.logger.Error("failed to check contract verification", fields...)
	}
	return err
}

// toVerificationResponse converts port.ContractVerification to GraphQL response
func toVerificationResponse(verification *port.ContractVerification) *ContractVerificationResponse {
	return &ContractVerificationResponse{
		Address:              verification.Address.Hex(),
		IsVerified:           verification.IsVerified,
		Name:                 verification.Name,
		CompilerVersion:      verification.CompilerVersion,
		OptimizationEnabled:  verification.OptimizationEnabled,
		OptimizationRuns:     verification.OptimizationRuns,
		SourceCode:           verification.SourceCode,
		ABI:                  verification.ABI,
		ConstructorArguments: verification.ConstructorArguments,
		VerifiedAt:           verification.VerifiedAt.Format(time.RFC3339),
		LicenseType:          verification.LicenseType,
		MatchGrade:           matchGradeValue(verification),
		Immutables:           verification.Immutables,
	}
}

// matchGradeValue is the matchGrade of a stored record, or nil when the record
// does not verify its contract.
func matchGradeValue(verification *port.ContractVerification) *string {
	if !verification.IsVerified {
		return nil
	}
	grade := verification.MatchGrade.APIValue()
	return &grade
}
