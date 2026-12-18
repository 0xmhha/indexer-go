// Package wbft is the chain capability for the WBFT consensus extra data.
//
// A WBFT header carries its consensus data in the header's extra field as one
// RLP list. The block hash rule, the gas tip of the Anzeon fee rule and the
// epoch info all read elements of that list, so the capability splits it in
// one place and the profile only chooses a Layout.
//
// Layouts (go-wbft and go-stablenet core/types/istanbul.go):
//
//	Standard  [vanity, randaoReveal, prevRound, prevPreparedSeal,
//	           prevCommittedSeal, round, preparedSeal, committedSeal,
//	           epochInfo]                                      9 elements
//	StableNet the same list with gasTip before epochInfo      10 elements
//
// The StableNet layout is the one that was verified against live blocks
// (x/stablenet/testdata/live_vectors.json). The Standard layout follows the
// go-wbft struct definition and is covered by synthetic vectors only; no real
// go-wbft block has been checked against it.
//
// The typed shapes (ExtraRLP and its parts) describe the StableNet layout.
//
// The package is chain-neutral: it imports no x/<chain> code and is imported
// by chain profiles only (pkg/chains/coupling_test.go).
package wbft
