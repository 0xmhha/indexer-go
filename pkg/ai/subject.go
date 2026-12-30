package ai

import "github.com/ethereum/go-ethereum/common"

// Subject is what a dossier is about: one address or one transaction.
type Subject struct {
	address *common.Address
	tx      *common.Hash
}

// AddressSubject is the subject of an account.
func AddressSubject(a common.Address) Subject { return Subject{address: &a} }

// TransactionSubject is the subject of a transaction.
func TransactionSubject(hash common.Hash) Subject { return Subject{tx: &hash} }
