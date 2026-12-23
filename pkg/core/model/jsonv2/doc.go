// Package jsonv2 writes model values as the version 2 JSON of blocks,
// transactions, receipts and logs: one shape for the eth_* and idx_* methods
// and for version 2 notification bodies.
//
// The shape is a public contract. After publication fields may only be added;
// a name, a format or a presence rule never changes.
//
// Names and formats follow the Ethereum execution JSON-RPC specification:
// quantities are 0x hex without leading zeros, data is 0x hex, the block
// nonce is 8 bytes, logsBloom is 256 bytes and addresses are lower case. Field
// order is fixed. The type number and the hash are the chain's own, taken
// from the model and never recomputed.
//
// Some fields are always there: to, contractAddress (null when there is
// none), transactions, uncles, logs, topics, removed, and accessList of a
// typed transaction. Every other field that a chain or a block may lack is
// left out when the model does not have it; an unknown value is never written
// as zero. A transaction in no block has null blockHash, blockNumber and
// transactionIndex. Logs have no blockTimestamp yet.
//
// Chain specific fields come from the model's extensions through
// model.ExtJSON, registered with the extension's storage codec. The package
// names no chain.
package jsonv2
