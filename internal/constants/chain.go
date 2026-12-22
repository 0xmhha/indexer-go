package constants

// WBFT Consensus Constants (StableOne specific)
const (
	// DefaultEpochLength is the default number of blocks per epoch
	// This matches the default epoch length in go-stablenet/consensus/wbft/config.go
	DefaultEpochLength = 10

	// DefaultMinParticipationRate is the minimum participation rate for healthy consensus
	// It is the 2/3 quorum as a percentage.
	DefaultMinParticipationRate = 66.7

	// DefaultConfirmationBlocks is the default number of confirmations to consider a block final
	DefaultConfirmationBlocks = 12
)

// Native Token Constants (StableOne specific)
const (
	// DefaultNativeTokenName is the name of the native token
	DefaultNativeTokenName = "WKRC"

	// DefaultNativeTokenSymbol is the symbol of the native token
	DefaultNativeTokenSymbol = "WKRC"

	// DefaultNativeTokenDecimals is the decimal places of the native token
	DefaultNativeTokenDecimals = 18
)

// CalculateEpochNumber returns the epoch number for a given block number
func CalculateEpochNumber(blockNumber uint64, epochLength uint64) uint64 {
	if epochLength == 0 {
		epochLength = DefaultEpochLength
	}
	return blockNumber / epochLength
}

// IsEpochBoundary returns true if the block is an epoch boundary
func IsEpochBoundary(blockNumber uint64, epochLength uint64) bool {
	if epochLength == 0 {
		epochLength = DefaultEpochLength
	}
	return blockNumber > 0 && blockNumber%epochLength == 0
}
