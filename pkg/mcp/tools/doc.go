// Package tools is what the MCP server of the engine serves: its read-only
// tools, resources and prompts. Register adds them to a server's
// configuration.
//
// Everything is read through the storage ports it is given and through
// pkg/ai. Nothing is asked of a node, so what the store does not hold is
// reported as absent or not available. The package links no node client,
// storage implementation or chain profile
// (TestPackageReachesNoNodeStorageOrChain).
//
// # Answers
//
// An answer states the latest indexed block (height) and whether the store
// gave one generation to every read (snapshot). Something the store does not
// have is found=false, not an error. Text from the chain is only ai.Untrusted
// (TestAnswerTypes). Numbers of 256 bits are decimal strings.
//
// # Structured queries
//
// indexer_query_relational reads a query.Spec, never SQL text. Names are
// looked up in the published part of the catalog, which has no opaque column,
// before the store is asked. Rows of a block above the answer's height are
// left out.
//
// # Size
//
// A tool result is sent twice, as an object and again as escaped text, so an
// answer encodes to at most a third of the server's answer size (at most
// 20 KiB): a byte of the object costs up to three in the message. Lists are
// cut to fit and say how many entries were left out; blobs are a hex preview
// and their length. The same store content gives the same answer.
package tools
