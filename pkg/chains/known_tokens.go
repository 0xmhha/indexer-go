package chains

import "github.com/ethereum/go-ethereum/common"

// KnownToken is token metadata a chain defines instead of the token
// contract reporting it, such as a native coin exposed as a token contract.
type KnownToken struct {
	Name     string
	Symbol   string
	Decimals int
}

// KnownTokenProfile is implemented by profiles that define the metadata of
// some token contracts themselves. The application asks the selected
// profile once it knows the node's chain id and gives the answer to its
// store, so each chain's store sees only its own profile's definitions.
type KnownTokenProfile interface {
	// KnownTokens returns the token metadata the profile defines on the
	// chain chainID, keyed by token contract. The caller owns the map; nil
	// means the profile defines none on that chain.
	KnownTokens(chainID uint64) map[common.Address]KnownToken
}

// KnownTokensOf returns the token metadata p defines on the chain chainID,
// nil when p is nil or defines none.
func KnownTokensOf(p Profile, chainID uint64) map[common.Address]KnownToken {
	if kp, ok := p.(KnownTokenProfile); ok {
		return kp.KnownTokens(chainID)
	}
	return nil
}
