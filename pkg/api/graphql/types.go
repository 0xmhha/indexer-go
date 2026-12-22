package graphql

import (
	"github.com/graphql-go/graphql"
)

var (
	// Scalar types
	bytesType   = graphql.String
	bigIntType  = graphql.String
	addressType = graphql.String
	hashType    = graphql.String
)

func init() {
	initTypes()
}

func initTypes() {
	// Initialize core blockchain types
	initCoreTypes()

	// Initialize connection/pagination types
	initConnectionTypes()

	// Initialize historical data types
	initHistoricalDataTypes()

	// Initialize input/filter types
	initInputTypes()

	// Initialize statistics and analytics types
	initStatsTypes()

	// Initialize governance and system contract types

	// Initialize miscellaneous types (must be before consensus types due to contractVerificationType dependency)
	initMiscTypes()

	// Initialize token metadata types (must be before consensus types due to tokenMetadataType dependency in addressOverviewType)
	initTokenMetadataTypes()

	// Initialize consensus/WBFT types (uses contractVerificationType from initMiscTypes)
	initAddressIndexingTypes()

	// Initialize token transfer types
	initTokenTypes()

	// Initialize reorganization and orphaned block types (uses core types)
	initReorgTypes()

	// Initialize EIP-7702 SetCode types
	initSetCodeTypes()

	// Initialize ERC-7579 Module types
	initModuleTypes()

}
