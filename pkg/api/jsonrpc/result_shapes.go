package jsonrpc

// The shapes pkg/core/model/jsonv2 writes, shared by the results of the
// version 2 document. A member is required when the encoder always writes it.
// What a chain's extension adds is declared with its codec (model.ExtJSON),
// so this file names no chain.

import "github.com/0xmhha/indexer-go/pkg/core/model"

// The names of the shared shapes.
const (
	shapeBlock           = "Block"
	shapeTransaction     = "Transaction"
	shapeReceipt         = "Receipt"
	shapeLog             = "Log"
	shapeAccessListEntry = "AccessListEntry"
	shapeAuthorization   = "Authorization"
	shapeWithdrawal      = "Withdrawal"
	// shapeContractCreation is what the methods about contracts answer, not a
	// shape of pkg/core/model/jsonv2.
	shapeContractCreation = "ContractCreation"
)

// bloomPattern and blockNoncePattern are data of a fixed length.
const (
	bloomPattern      = `^0x[0-9a-f]{512}$`
	blockNoncePattern = `^0x[0-9a-f]{16}$`
)

// extensionsText says what the extensions of an object are.
const extensionsText = "what a chain adds beyond the members described here, by the name of the extension"

// The values results are made of.
var (
	quantityResult = stringResult(ResultPatternQuantity)
	addressResult  = stringResult(ResultPatternAddress)
	hashResult     = stringResult(ResultPatternHash)
	dataResult     = stringResult(ResultPatternData)
	booleanResult  = ResultSchema{Type: ResultBoolean}
	// anyMembers is an object whose members are not described.
	anyMembers = ResultSchema{Type: ResultObject, AdditionalProperties: &ResultSchema{}}
)

// stringResult is a string of pattern, or any string when it is empty.
func stringResult(pattern string) ResultSchema {
	return ResultSchema{Type: ResultString, Pattern: pattern}
}

func refResult(shape string) ResultSchema { return ResultSchema{Ref: shape} }

func arrayResult(items ResultSchema) ResultSchema {
	return ResultSchema{Type: ResultArray, Items: &items}
}

func anyOfResult(forms ...ResultSchema) ResultSchema { return ResultSchema{AnyOf: forms} }

// nullableResult is s or null.
func nullableResult(s ResultSchema) ResultSchema {
	return anyOfResult(s, ResultSchema{Type: ResultNull})
}

// shapeMember is a member of a shape and whether it is always written.
type shapeMember struct {
	name     string
	schema   ResultSchema
	required bool
}

func always(name string, s ResultSchema) shapeMember { return shapeMember{name, s, true} }

// told describes m.
func told(m shapeMember, text string) shapeMember {
	m.schema.Description = text
	return m
}

func sometimes(name string, s ResultSchema) shapeMember { return shapeMember{name, s, false} }

func objectResult(members ...shapeMember) ResultSchema {
	out := ResultSchema{Type: ResultObject}
	for _, m := range members {
		out.Properties = append(out.Properties, ResultMember{Name: m.name, Schema: m.schema})
		if m.required {
			out.Required = append(out.Required, m.name)
		}
	}
	return out
}

// resultShapes returns the shared shapes, with the members of the extensions
// linked into this binary.
func resultShapes() map[string]ResultSchema {
	transactions := arrayResult(anyOfResult(hashResult, refResult(shapeTransaction)))
	transactions.Description = "transaction hashes, or transaction objects when they were asked for"
	shapes := map[string]ResultSchema{
		shapeBlock: objectResult(
			always("number", quantityResult),
			always("hash", hashResult),
			always("parentHash", hashResult),
			always("nonce", stringResult(blockNoncePattern)),
			always("sha3Uncles", hashResult),
			sometimes("logsBloom", stringResult(bloomPattern)),
			always("transactionsRoot", hashResult),
			always("stateRoot", hashResult),
			always("receiptsRoot", hashResult),
			always("miner", addressResult),
			sometimes("difficulty", quantityResult),
			always("extraData", dataResult),
			always("mixHash", hashResult),
			sometimes("size", quantityResult),
			always("gasLimit", quantityResult),
			always("gasUsed", quantityResult),
			always("timestamp", quantityResult),
			sometimes("baseFeePerGas", quantityResult),
			sometimes("withdrawalsRoot", hashResult),
			sometimes("blobGasUsed", quantityResult),
			sometimes("excessBlobGas", quantityResult),
			sometimes("parentBeaconBlockRoot", hashResult),
			sometimes("requestsHash", hashResult),
			always("transactions", transactions),
			always("uncles", arrayResult(hashResult)),
			sometimes("withdrawals", arrayResult(refResult(shapeWithdrawal))),
			told(sometimes(model.ExtensionsField, anyMembers), extensionsText),
		),
		shapeTransaction: objectResult(
			always("blockHash", nullableResult(hashResult)),
			always("blockNumber", nullableResult(quantityResult)),
			always("from", addressResult),
			always("gas", quantityResult),
			told(sometimes("gasPrice", quantityResult),
				"the signed price of types 0x0 and 0x1; the price paid for the others, left out when it is not known"),
			sometimes("maxFeePerGas", quantityResult),
			sometimes("maxPriorityFeePerGas", quantityResult),
			sometimes("maxFeePerBlobGas", quantityResult),
			always("hash", hashResult),
			always("input", dataResult),
			always("nonce", quantityResult),
			always("to", nullableResult(addressResult)),
			always("transactionIndex", nullableResult(quantityResult)),
			sometimes("value", quantityResult),
			always("type", quantityResult),
			sometimes("accessList", arrayResult(refResult(shapeAccessListEntry))),
			sometimes("chainId", quantityResult),
			sometimes("blobVersionedHashes", arrayResult(hashResult)),
			sometimes("authorizationList", arrayResult(refResult(shapeAuthorization))),
			sometimes("v", quantityResult),
			sometimes("r", quantityResult),
			sometimes("s", quantityResult),
			sometimes("yParity", quantityResult),
			told(sometimes(model.ExtensionsField, anyMembers), extensionsText),
		),
		shapeReceipt: objectResult(
			always("transactionHash", hashResult),
			always("transactionIndex", quantityResult),
			always("blockHash", hashResult),
			always("blockNumber", quantityResult),
			always("from", addressResult),
			always("to", nullableResult(addressResult)),
			always("cumulativeGasUsed", quantityResult),
			always("gasUsed", quantityResult),
			always("contractAddress", nullableResult(addressResult)),
			always("logs", arrayResult(refResult(shapeLog))),
			sometimes("logsBloom", stringResult(bloomPattern)),
			always("type", quantityResult),
			// Every stored receipt has one. A receipt from before Byzantium has a
			// state root instead; such blocks cannot be indexed today.
			told(sometimes("status", quantityResult), "0x1 for success and 0x0 for failure; a receipt from before Byzantium has none"),
			sometimes("effectiveGasPrice", quantityResult),
			sometimes("blobGasUsed", quantityResult),
			sometimes("blobGasPrice", quantityResult),
			told(sometimes(model.ExtensionsField, anyMembers), extensionsText),
		),
		shapeLog: objectResult(
			always("address", addressResult),
			always("topics", arrayResult(hashResult)),
			always("data", dataResult),
			always("blockNumber", quantityResult),
			always("transactionHash", hashResult),
			always("transactionIndex", quantityResult),
			always("blockHash", hashResult),
			always("logIndex", quantityResult),
			always("removed", booleanResult),
		),
		shapeAccessListEntry: objectResult(
			always("address", addressResult),
			always("storageKeys", arrayResult(hashResult)),
		),
		shapeAuthorization: objectResult(
			sometimes("chainId", quantityResult),
			always("address", addressResult),
			always("nonce", quantityResult),
			always("yParity", quantityResult),
			sometimes("r", quantityResult),
			sometimes("s", quantityResult),
		),
		shapeContractCreation: objectResult(
			always("contractAddress", addressResult),
			always("creator", addressResult),
			always("transactionHash", hashResult),
			always("blockNumber", quantityResult),
			told(always("timestamp", quantityResult), "the time of the block in seconds"),
			told(always("initCodeSize", quantityResult), "the length of the creation input in bytes"),
		),
		shapeWithdrawal: objectResult(
			always("index", quantityResult),
			always("validatorIndex", quantityResult),
			always("address", addressResult),
			always("amount", quantityResult),
		),
	}
	addAssetShapes(shapes)
	addExtensionMembers(shapes)
	return shapes
}

// addExtensionMembers adds the top level members the registered extensions
// declare to the shapes that hold them.
func addExtensionMembers(shapes map[string]ResultSchema) {
	names := map[model.ExtJSONObject]string{
		model.ExtJSONBlock: shapeBlock, model.ExtJSONTransaction: shapeTransaction, model.ExtJSONReceipt: shapeReceipt,
	}
	values := map[model.ExtJSONType]ResultSchema{
		model.ExtJSONAddress: addressResult, model.ExtJSONHash: hashResult, model.ExtJSONQuantity: quantityResult,
	}
	for _, key := range model.RegisteredExtKeys() {
		// Members were checked when the codec was registered.
		for _, m := range key.JSON().Members {
			shape := shapes[names[m.Object]]
			shape.Properties = append(shape.Properties, ResultMember{Name: m.Name, Schema: values[m.Type]})
			shapes[names[m.Object]] = shape
		}
	}
}
