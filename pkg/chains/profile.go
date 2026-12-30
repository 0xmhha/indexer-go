// Package chains defines chain profiles: the place where everything specific
// to one blockchain lives (node detection, decoding RPC responses into the
// neutral model including chain-specific transaction types, and the features
// a chain enables by default). The indexer core only sees pkg/core/model.
package chains

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// ErrPreByzantiumReceipt means a receipt carries a 32-byte post-state root
// instead of a status (a block before Byzantium). The model has no field for
// the root, so the receipt cannot be stored without a wrong Status. Ingest
// stops at that block; it is not skipped and retrying cannot fix it.
//
// The check is part of decoding receipts (DecodeReceipts, DeriveReceipts), so
// readers that never use a receipt's status stop too: declared mode reading
// era1 archives, and the execution state and blob providers. Chains that
// start at Byzantium (StableNet, Arc, WEMIX, go-wbft) are not affected.
var ErrPreByzantiumReceipt = errors.New("chains: pre-Byzantium receipt (post-state root instead of status)")

// NodeInfo is what detection knows about a node.
type NodeInfo struct {
	ClientVersion string // web3_clientVersion
	ChainID       uint64 // eth_chainId
}

// Profile describes one chain family.
type Profile interface {
	// ID is the profile name used in configuration ("evm", "stablenet").
	ID() string
	// Detect reports whether the node belongs to this profile.
	Detect(info NodeInfo) bool
	// DecodeBlock converts an eth_getBlockByNumber/ByHash result with full
	// transactions into the model. It recovers senders and verifies every
	// transaction hash it can compute.
	DecodeBlock(raw json.RawMessage) (*model.Block, error)
	// DecodeReceipts converts an eth_getBlockReceipts result into the model.
	// The returned receipts and logs belong to the caller, which may write to
	// them: they must not be shared with other calls or kept by the profile.
	DecodeReceipts(raw json.RawMessage) ([]*model.Receipt, error)
	// Features lists features this chain enables by default.
	Features() []string
}

// BinaryProfile is a profile that can also decode consensus (RLP) encodings,
// as stored in history archives such as era1 files. Those hold no derived
// receipt fields, so the profile computes them with its chain's rules.
type BinaryProfile interface {
	Profile
	// DecodeBlockRLP converts a block's header and body RLP into the model,
	// computing the block hash with the chain's header hash rule.
	DecodeBlockRLP(header, body []byte) (*model.Block, error)
	// DeriveReceipts converts the consensus encoding of a block's receipts
	// (an RLP list) into the model and fills the fields derived from the
	// block: transaction hash and type, block location, gas used, contract
	// address, log positions and effective gas price.
	DeriveReceipts(b *model.Block, receipts []byte) ([]*model.Receipt, error)
}

// CommitmentProfile is implemented by profiles that say whether a block read
// over RPC is compared with its header (VerifyCommitments). A profile that
// does not implement it is verified.
type CommitmentProfile interface {
	VerifiesCommitments() bool
}

// KnownTxTypesProfile is implemented by profiles that know every transaction
// type of their chain, so that a block with another one is refused. Without
// it, or when it returns false, the two roots of such a block are not
// compared. A profile that is not verified refuses nothing.
type KnownTxTypesProfile interface {
	RefusesUnknownTxTypes() bool
}

// HeaderCodec authenticates a header independently of its body. JSON encoding
// must recompute the profile's hash even if ordinary RPC decoding is relaxed.
type HeaderCodec interface {
	EncodeHeaderJSON(json.RawMessage) ([]byte, error)
	DecodeHeaderRLP([]byte) (*model.Block, error)
}

type registration struct {
	profile  Profile
	priority int
}

var (
	mu       sync.RWMutex
	registry = map[string]registration{}
	aliases  = map[string]string{} // alias -> profile id
)

// Register adds a profile. Higher priority profiles are tried first during
// detection, so specific chains (StableNet) must outrank the generic EVM
// profile. Registering the same id twice panics: it is a wiring bug.
func Register(p Profile, priority int) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[p.ID()]; dup {
		panic(fmt.Sprintf("chains: profile %q registered twice", p.ID()))
	}
	registry[p.ID()] = registration{profile: p, priority: priority}
}

// RegisterAlias adds another name for a profile, such as a former chain
// name still used in configuration ("stableone" for "stablenet").
// Registering an alias twice panics: it is a wiring bug.
func RegisterAlias(alias, id string) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := aliases[alias]; dup {
		panic(fmt.Sprintf("chains: alias %q registered twice", alias))
	}
	aliases[alias] = id
}

// Names that select detection from the node instead of naming a profile:
// "auto", and "anvil", a former adapter type with no profile of its own.
const (
	DetectName       = "auto"
	LegacyDetectName = "anvil"
)

// Selectable reports whether name may select a profile: empty or a
// detection name (detect from the node), or a registered id or alias.
func Selectable(name string) bool {
	if name == "" || name == DetectName || name == LegacyDetectName {
		return true
	}
	_, ok := Lookup(name)
	return ok
}

// Lookup returns the profile registered under id or an alias of it.
func Lookup(id string) (Profile, bool) {
	mu.RLock()
	defer mu.RUnlock()
	if target, ok := aliases[id]; ok {
		id = target
	}
	r, ok := registry[id]
	return r.profile, ok
}

// Names returns the id of p followed by its aliases, sorted.
func Names(p Profile) []string {
	mu.RLock()
	defer mu.RUnlock()
	var out []string
	for alias, id := range aliases {
		if id == p.ID() {
			out = append(out, alias)
		}
	}
	sort.Strings(out)
	return append([]string{p.ID()}, out...)
}

// Detect returns the highest-priority profile that accepts the node.
func Detect(info NodeInfo) (Profile, error) {
	for _, p := range ordered() {
		if p.Detect(info) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("chains: no profile accepts node %q (chain id %d)", info.ClientVersion, info.ChainID)
}

// IDs lists registered profile ids in detection order.
func IDs() []string {
	ps := ordered()
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID()
	}
	return out
}

func ordered() []Profile {
	mu.RLock()
	defer mu.RUnlock()
	regs := make([]registration, 0, len(registry))
	for _, r := range registry {
		regs = append(regs, r)
	}
	sort.Slice(regs, func(i, j int) bool {
		if regs[i].priority != regs[j].priority {
			return regs[i].priority > regs[j].priority
		}
		return regs[i].profile.ID() < regs[j].profile.ID()
	})
	out := make([]Profile, len(regs))
	for i, r := range regs {
		out[i] = r.profile
	}
	return out
}
