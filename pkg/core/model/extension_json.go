package model

import (
	"fmt"
	"slices"
	"strings"
)

// ExtensionsField is the JSON member that holds the nested values of
// extensions, so no extension may claim it as a top level name.
const ExtensionsField = "extensions"

// standardJSONNames are the members of the version 2 shape of blocks,
// transactions, receipts and logs: what jsonv2 writes, and the names kept for
// members it may write later (blockTimestamp, root, totalDifficulty). No
// extension may declare one. It is never written to.
var standardJSONNames = [...]string{
	"accessList", "address", "authorizationList", "baseFeePerGas", "blobGasPrice", "blobGasUsed",
	"blobVersionedHashes", "blockHash", "blockNumber", "blockTimestamp", "chainId", "contractAddress",
	"cumulativeGasUsed", "data", "difficulty", "effectiveGasPrice", "excessBlobGas", ExtensionsField,
	"extraData", "from", "gas", "gasLimit", "gasPrice", "gasUsed", "hash", "input", "logIndex", "logs",
	"logsBloom", "maxFeePerBlobGas", "maxFeePerGas", "maxPriorityFeePerGas", "miner", "mixHash", "nonce",
	"number", "parentBeaconBlockRoot", "parentHash", "r", "receiptsRoot", "removed", "requestsHash", "root",
	"s", "sha3Uncles", "size", "stateRoot", "status", "timestamp", "to", "topics", "totalDifficulty",
	"transactionHash", "transactionIndex", "transactions", "transactionsRoot", "type", "uncles", "v",
	"value", "withdrawals", "withdrawalsRoot", "yParity",
}

// IsStandardJSONName reports whether name belongs to the version 2 shape, so
// an extension cannot declare it.
func IsStandardJSONName(name string) bool { return slices.Contains(standardJSONNames[:], name) }

// NoJSON is the JSON form of an extension that is stored but deliberately
// adds nothing to version 2 JSON, for example a value the indexer keeps for
// its own use and the chain's node does not answer. Every codec names a form,
// so that chain data is never left out by forgetting one.
func NoJSON() *ExtJSON {
	return &ExtJSON{Encode: func(any) (ExtJSONValue, error) { return ExtJSONValue{}, nil }}
}

// ExtJSON is the public JSON form of an extension (pkg/core/model/jsonv2).
// The names and formats it writes are a public contract: after publication
// they can only be added to.
type ExtJSON struct {
	// Names are the top level members Encode may write. They cannot be
	// standard names, and two registered extensions cannot declare the same
	// one.
	Names []string
	// Members says which object each of Names is written to and what its
	// value is, for the result schemas the APIs publish. A name without one is
	// not described there.
	Members []ExtJSONMember
	// Encode returns the JSON form of one value of the extension.
	Encode func(v any) (ExtJSONValue, error)
}

// ExtJSONMember describes one top level member.
type ExtJSONMember struct {
	Name   string
	Object ExtJSONObject
	Type   ExtJSONType
}

// ExtJSONObject is a kind of object an extension adds members to.
type ExtJSONObject string

// The objects with top level members of extensions.
const (
	ExtJSONBlock       ExtJSONObject = "block"
	ExtJSONTransaction ExtJSONObject = "transaction"
	ExtJSONReceipt     ExtJSONObject = "receipt"
)

// ExtJSONType is the form of a member's value: a string of lower case hex.
type ExtJSONType string

// The forms of member values.
const (
	ExtJSONAddress  ExtJSONType = "address"
	ExtJSONHash     ExtJSONType = "hash"
	ExtJSONQuantity ExtJSONType = "quantity"
)

// ExtJSONValue is what one extension value adds to the JSON of its block,
// transaction or receipt.
type ExtJSONValue struct {
	// Top are members of the object itself, written in this order. A member
	// the value does not have is left out, as is one whose Value is null in
	// JSON (nil, a nil pointer).
	Top []ExtJSONField
	// Nested is written as extensions.<key name>; a value that is null in
	// JSON writes nothing. It is marshaled with encoding/json, so a struct
	// fixes its member order. Output that is not valid UTF-8 or repeats an
	// object key is an error.
	Nested any
}

// ExtJSONField is one top level member.
type ExtJSONField struct {
	Name  string
	Value any
}

// JSON returns the JSON form registered with the key's codec, or nil.
func (k *ExtKey) JSON() *ExtJSON {
	extKeysMu.RLock()
	defer extKeysMu.RUnlock()
	if k.codec == nil {
		return nil
	}
	return k.codec.JSON
}

// RegisteredExtKeys returns every key with a registered codec, ordered by
// name.
func RegisteredExtKeys() []*ExtKey {
	extKeysMu.RLock()
	defer extKeysMu.RUnlock()
	keys := make([]*ExtKey, 0, len(extKeys))
	for _, k := range extKeys {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b *ExtKey) int { return strings.Compare(a.name, b.name) })
	return keys
}

// checkExtJSON panics if j is missing, declares a name that cannot be a top
// level member or that another extension declares, or describes a member it
// does not declare. extKeysMu is held.
func checkExtJSON(k *ExtKey, j *ExtJSON) {
	if j == nil || j.Encode == nil {
		panic(fmt.Sprintf("model: extension %q has no JSON form (see NoJSON)", k.name))
	}
	for _, name := range j.Names {
		if name == "" || IsStandardJSONName(name) {
			panic(fmt.Sprintf("model: extension %q declares the reserved JSON name %q", k.name, name))
		}
		for _, other := range extKeys {
			if other != k && slices.Contains(other.codec.JSON.Names, name) {
				panic(fmt.Sprintf("model: extensions %q and %q both declare the JSON name %q", other.name, k.name, name))
			}
		}
	}
	for i, m := range j.Members {
		twice := slices.ContainsFunc(j.Members[:i], func(o ExtJSONMember) bool {
			return o.Name == m.Name && o.Object == m.Object
		})
		if !slices.Contains(j.Names, m.Name) || twice {
			panic(fmt.Sprintf("model: extension %q describes the JSON name %q, which it does not declare, or twice", k.name, m.Name))
		}
		switch m.Object {
		case ExtJSONBlock, ExtJSONTransaction, ExtJSONReceipt:
		default:
			panic(fmt.Sprintf("model: extension %q describes %q of an unknown object %q", k.name, m.Name, m.Object))
		}
		switch m.Type {
		case ExtJSONAddress, ExtJSONHash, ExtJSONQuantity:
		default:
			panic(fmt.Sprintf("model: extension %q describes %q with an unknown type %q", k.name, m.Name, m.Type))
		}
	}
}
