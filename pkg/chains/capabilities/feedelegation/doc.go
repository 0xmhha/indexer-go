// Package feedelegation is the chain capability for fee delegation
// transactions (type 0x16): an EIP-1559 transaction signed by its sender and
// wrapped with a fee payer that pays the gas and co-signs. The wire format is
// the same on the chains that have it.
//
// The capability decodes the transaction from an RPC object and from its
// canonical encoding, stores the fee payer part as a model extension and
// registers one fee delegation scheme with pkg/chains. Behaviour that differs
// between chains is chosen by options, never by a default: a profile states
// how it treats a transaction whose fee payer signature is invalid and which
// rule gives the effective gas price of a block without a base fee.
//
// Wire format (go-stablenet v1.1.0):
//
//	encoding  = 0x16 || rlp([sender, feePayer, fv, fr, fs])
//	sender    = [chainId, nonce, tip, feeCap, gas, to, value, data, accessList, v, r, s]
//	hash      = keccak256(encoding)
//	from      = ecrecover(EIP-1559 sighash of the sender fields, v, r, s)
//	feePayer  = ecrecover(keccak256(0x16 || rlp([sender, feePayer])), fv, fr, fs)
//
// The package is chain-neutral: it imports no x/<chain> code and is imported
// by chain profiles only (pkg/chains/coupling_test.go).
package feedelegation
