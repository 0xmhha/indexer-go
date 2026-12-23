package graphql

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/graphql-go/graphql"
)

// TypeRegistry holds the core object types of one schema, so that a field an
// extension adds to a type shows in that schema only. PageInfo, the scalars,
// enums and input types are not in it: every schema shares them and nothing
// changes them.
type TypeRegistry struct {
	// objects maps a type name to its type, the names AddTypeField takes.
	objects map[string]*graphql.Object
	// built is set once the schema is built: requests read the types then.
	built bool

	// Blocks, transactions, receipts, logs and their parts.
	accessListEntryType   *graphql.Object
	feePayerSignatureType *graphql.Object
	decodedParamType      *graphql.Object
	decodedLogType        *graphql.Object
	logType               *graphql.Object
	receiptType           *graphql.Object
	transactionType       *graphql.Object
	blockType             *graphql.Object

	// Connections of blocks, transactions and logs.
	blockConnectionType       *graphql.Object
	blockRangeResultType      *graphql.Object
	transactionConnectionType *graphql.Object
	logConnectionType         *graphql.Object

	// Historical balances.
	balanceSnapshotType          *graphql.Object
	balanceHistoryConnectionType *graphql.Object

	// Statistics, analytics and search.
	minerStatsType           *graphql.Object
	tokenBalanceType         *graphql.Object
	searchResultType         *graphql.Object
	gasStatsType             *graphql.Object
	addressGasStatsType      *graphql.Object
	networkMetricsType       *graphql.Object
	addressActivityStatsType *graphql.Object
	addressStatsType         *graphql.Object

	// Contract verification.
	contractVerificationType *graphql.Object
	immutablePositionType    *graphql.Object
	immutableValueType       *graphql.Object

	// Token metadata and holders.
	tokenMetadataType           *graphql.Object
	tokenMetadataConnectionType *graphql.Object
	tokenHolderType             *graphql.Object
	tokenHolderConnectionType   *graphql.Object
	tokenHolderStatsType        *graphql.Object

	// Address indexing.
	contractCreationType    *graphql.Object
	addressOverviewType     *graphql.Object
	internalTransactionType *graphql.Object

	// Token transfers and the address indexing lists.
	erc20TransferType                 *graphql.Object
	erc721TransferType                *graphql.Object
	nftOwnershipType                  *graphql.Object
	contractCreationConnectionType    *graphql.Object
	internalTransactionConnectionType *graphql.Object
	erc20TransferConnectionType       *graphql.Object
	erc721TransferConnectionType      *graphql.Object
	nftOwnershipConnectionType        *graphql.Object

	// Reorganizations and orphaned blocks.
	blockRefType            *graphql.Object
	reorgType               *graphql.Object
	orphanedBlockType       *graphql.Object
	orphanedTransactionType *graphql.Object

	// EIP-7702 SetCode.
	setCodeAuthBaseType                *graphql.Object
	setCodeAuthorizationType           *graphql.Object
	setCodeAuthorizationConnectionType *graphql.Object
	addressSetCodeInfoType             *graphql.Object

	// ERC-7579 modules.
	installedModuleType           *graphql.Object
	installedModuleConnectionType *graphql.Object
	moduleStatsType               *graphql.Object
	moduleStatsConnectionType     *graphql.Object
	accountModulesType            *graphql.Object

	// Execution state.
	executionAccountType *graphql.Object
	executionStorageType *graphql.Object
	executionCodeType    *graphql.Object

	// Notifications.
	notificationDestinationType *graphql.Object
	notificationFilterType      *graphql.Object
	notificationSettingType     *graphql.Object
	notificationStatsType       *graphql.Object
	notificationType            *graphql.Object
	deliveryHistoryType         *graphql.Object
	deliveryResultType          *graphql.Object
	expressionCheckType         *graphql.Object

	// Registered contracts.
	registeredContractType   *graphql.Object
	dynamicContractEventType *graphql.Object
}

// newTypeRegistry builds a set of core types. A type is built after the
// types its fields name.
func newTypeRegistry() *TypeRegistry {
	r := &TypeRegistry{objects: map[string]*graphql.Object{}}
	r.initCoreTypes()
	r.initConnectionTypes()
	r.initHistoricalDataTypes()
	r.initStatsTypes()
	r.initMiscTypes()
	r.initTokenMetadataTypes()
	r.initAddressIndexingTypes()
	r.initTokenTypes()
	r.initReorgTypes()
	r.initSetCodeTypes()
	r.initModuleTypes()
	r.initExecutionTypes()
	r.initNotificationTypes()
	r.initExpressionCheckType()
	r.initDynamicContractTypes()
	return r
}

// newObject builds an object type and records it by name.
func (r *TypeRegistry) newObject(config graphql.ObjectConfig) *graphql.Object {
	if _, dup := r.objects[config.Name]; dup {
		panic(fmt.Sprintf("graphql: type %q defined twice", config.Name))
	}
	object := graphql.NewObject(config)
	r.objects[config.Name] = object
	return object
}

// addField adds a field to the named type. A name the type already has
// panics, as other duplicate definitions do.
func (r *TypeRegistry) addField(typeName, fieldName string, field *graphql.Field) {
	if r.built {
		panic(fmt.Sprintf("graphql: field %q added after the schema was built", typeName+"."+fieldName))
	}
	object, ok := r.objects[typeName]
	if !ok {
		panic(fmt.Sprintf("graphql: unknown type %q; fields can be added to %s",
			typeName, strings.Join(slices.Sorted(maps.Keys(r.objects)), ", ")))
	}
	// graphql-go drops these silently.
	if fieldName == "" || field == nil {
		panic(fmt.Sprintf("graphql: field %q of %q has no name or definition", fieldName, typeName))
	}
	if _, dup := object.Fields()[fieldName]; dup {
		panic(fmt.Sprintf("graphql: field %q defined twice", typeName+"."+fieldName))
	}
	object.AddFieldConfig(fieldName, field)
}
