// Package aa holds the account abstraction processors: SetCode
// authorizations (EIP-7702), UserOperations (ERC-4337) and smart account
// module events (ERC-7579). Each processor reads the chain-neutral model
// (pkg/core/model) and writes through a small storage interface it declares
// itself (SetCodeIndexer, UserOpIndexer, ModuleIndexer).
//
// The processors do not run by themselves. The aa.eip7702, aa.erc4337 and
// aa.erc7579 features (internal/features/aa) attach them to the block
// pipeline. The package does not import pkg/fetch.
package aa
