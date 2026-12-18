package feedelegation

import (
	"sync"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// SchemeName is the name of the scheme registered with pkg/chains. It exists
// only in memory; stored data carries ExtensionName.
const SchemeName = "feedelegation"

// Capability decodes fee delegation transactions under one set of options.
type Capability struct {
	cfg config
}

// New returns a capability with the given options without registering it.
// WithInvalidFeePayerPolicy and WithNoBaseFeeRule are required.
func New(opts ...Option) (*Capability, error) {
	cfg, err := resolve(opts)
	if err != nil {
		return nil, err
	}
	return &Capability{cfg: cfg}, nil
}

var (
	registerMu sync.Mutex
	registered *Capability
)

// Register returns the process-wide capability and registers its scheme with
// pkg/chains on the first successful call. Every profile that uses the
// capability calls Register with the same options and gets the same value. A
// call with different options fails with ErrConflictingOptions instead of
// panicking in the registry.
func Register(opts ...Option) (*Capability, error) {
	c, err := New(opts...)
	if err != nil {
		return nil, err
	}
	registerMu.Lock()
	defer registerMu.Unlock()
	if registered != nil {
		if registered.cfg != c.cfg {
			return nil, ErrConflictingOptions
		}
		return registered, nil
	}
	chains.RegisterFeeDelegation(chains.FeeDelegationScheme{
		Name:  SchemeName,
		Types: []uint8{TxType},
		Of: func(tx *model.Transaction) (*chains.FeeDelegation, bool) {
			fd, ok := Of(tx)
			if !ok {
				return nil, false
			}
			return &chains.FeeDelegation{Payer: fd.FeePayer, V: fd.V, R: fd.R, S: fd.S}, true
		},
	})
	registered = c
	return c, nil
}
