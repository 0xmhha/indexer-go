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
// Defining the native coin contract (NativeCoinProfile) lists the native
// balance under it in token balances.
type KnownTokenProfile interface {
	// KnownTokens returns the token metadata the profile defines on the
	// chain chainID, keyed by token contract. The caller owns the map; nil
	// means the profile defines none on that chain.
	KnownTokens(chainID uint64) map[common.Address]KnownToken
}

// KnownTokensDefiner is implemented by KnownTokenProfiles that can tell,
// without a chain id, whether they define token metadata on any chain at
// all (evm.Profile: whether evm.WithKnownTokens was given). A profile that
// embeds one and overrides KnownTokens must override DefinesKnownTokens too.
type KnownTokensDefiner interface {
	DefinesKnownTokens() bool
}

// DefinesKnownTokens reports whether p may define token metadata on some
// chain: p is a KnownTokenProfile and, if it is a KnownTokensDefiner, says
// it does.
func DefinesKnownTokens(p Profile) bool {
	if _, ok := p.(KnownTokenProfile); !ok {
		return false
	}
	if d, ok := p.(KnownTokensDefiner); ok {
		return d.DefinesKnownTokens()
	}
	return true
}

// KnownTokensOf returns the token metadata p defines on the chain chainID,
// nil when p is nil or defines none.
func KnownTokensOf(p Profile, chainID uint64) map[common.Address]KnownToken {
	if kp, ok := p.(KnownTokenProfile); ok {
		return kp.KnownTokens(chainID)
	}
	return nil
}
