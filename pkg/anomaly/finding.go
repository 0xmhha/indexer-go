package anomaly

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Reasons NewFinding refuses a finding, besides ErrUnknownValue.
var (
	ErrMissingDetector    = errors.New("missing detector id or version")
	ErrMissingChainID     = errors.New("missing chain id")
	ErrMissingBlockNumber = errors.New("missing block number")
	ErrMissingBlockHash   = errors.New("missing block hash")
	ErrEvidence           = errors.New("malformed evidence")
	ErrInvalidText        = errors.New("text is not UTF-8 or has a NUL byte")
)

// Subject is what a finding is about: an account or a transaction. The zero
// Subject is for findings about the block as a whole.
type Subject struct{ value string }

// AddressSubject is the subject of an account, in lower-case hex.
func AddressSubject(a common.Address) Subject { return Subject{hexutil.Encode(a[:])} }

// TransactionSubject is the subject of a transaction, in lower-case hex.
func TransactionSubject(hash common.Hash) Subject { return Subject{hash.Hex()} }

// String returns the hex form, or "" for the zero Subject.
func (s Subject) String() string { return s.value }

// EvidenceKind says what an EvidenceRef points at. The values are meant to be
// stored and published, so they do not change.
type EvidenceKind string

// The kinds of evidence.
const (
	EvidenceBlock       EvidenceKind = "block"
	EvidenceTransaction EvidenceKind = "transaction"
	EvidenceLog         EvidenceKind = "log"
)

// EvidenceRef points at indexed data that supports a finding: a block, or a
// transaction or log in it. The block is meant to be the finding's own or an
// ancestor of it. NewFinding cannot check that, so whatever saves findings has
// to. Make one with BlockEvidence, TransactionEvidence or LogEvidence.
type EvidenceRef struct {
	Kind      EvidenceKind `json:"kind"`
	BlockHash common.Hash  `json:"blockHash"`
	// Key is "" for a block, the transaction hash for a transaction and the
	// log index in the block, in decimal, for a log.
	Key string `json:"key"`
}

// BlockEvidence points at a block.
func BlockEvidence(blockHash common.Hash) EvidenceRef {
	return EvidenceRef{Kind: EvidenceBlock, BlockHash: blockHash}
}

// TransactionEvidence points at a transaction of a block.
func TransactionEvidence(blockHash, txHash common.Hash) EvidenceRef {
	return EvidenceRef{Kind: EvidenceTransaction, BlockHash: blockHash, Key: txHash.Hex()}
}

// LogEvidence points at the log with the given index in a block.
func LogEvidence(blockHash common.Hash, logIndex uint) EvidenceRef {
	return EvidenceRef{Kind: EvidenceLog, BlockHash: blockHash, Key: strconv.FormatUint(uint64(logIndex), 10)}
}

func (r EvidenceRef) valid() bool {
	if r.BlockHash == (common.Hash{}) {
		return false
	}
	switch r.Kind {
	case EvidenceBlock:
		return r.Key == ""
	case EvidenceTransaction:
		return r.Key == common.HexToHash(r.Key).Hex()
	case EvidenceLog:
		n, err := strconv.ParseUint(r.Key, 10, 64)
		return err == nil && r.Key == strconv.FormatUint(n, 10)
	}
	return false
}

// compareEvidence orders by kind, then block hash, then key, each as bytes.
func compareEvidence(a, b EvidenceRef) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), a.BlockHash.Cmp(b.BlockHash), cmp.Compare(a.Key, b.Key))
}

// ID identifies a finding. It depends only on the detector's id and version,
// the chain, the block hash, the subject and the rule key, so analyzing a
// block again gives the same ID and a block of another branch gives another.
type ID [16]byte

// String returns the ID in hex.
func (id ID) String() string { return hex.EncodeToString(id[:]) }

// MarshalText writes the ID as String does.
func (id ID) MarshalText() ([]byte, error) { return []byte(id.String()), nil }

// newID hashes the parts, each after its length, so that two different lists
// of parts never give the same input. Changing this changes every ID.
func newID(parts ...[]byte) ID {
	var in []byte
	for _, p := range parts {
		in = binary.BigEndian.AppendUint64(in, uint64(len(p)))
		in = append(in, p...)
	}
	sum := sha256.Sum256(in)
	return ID(sum[:len(ID{})])
}

// validText reports whether s can be stored as text.
func validText(s ...string) bool {
	for _, v := range s {
		if !utf8.ValidString(v) || strings.IndexByte(v, 0) >= 0 {
			return false
		}
	}
	return true
}

// FindingParams is what NewFinding makes a Finding from.
type FindingParams struct {
	DetectorID      string
	DetectorVersion string
	Category        Category
	Severity        Severity
	Score           Score

	// ChainID, BlockNumber and BlockHash name the block the finding was made
	// at, and are required. Block 0 is a valid block, so a missing number is
	// a nil BlockNumber, not 0: write new(view.Number()). Chain id 0 and the
	// zero hash name no chain and no block, and count as missing.
	ChainID     uint64
	BlockNumber *uint64
	BlockHash   common.Hash

	Subject Subject
	// DetectorID, DetectorVersion and RuleKey are UTF-8 without NUL bytes.
	//
	// RuleKey tells apart the findings one detector reports about the same
	// subject in one block. It may be empty.
	RuleKey  string
	Evidence []EvidenceRef
	// OmittedEvidence is the number of references the detector left out of
	// Evidence to keep the finding small.
	OmittedEvidence uint
}

// Finding is one judgement of a detector. It does not change after NewFinding
// made it; the zero Finding is not a finding.
type Finding struct {
	id ID
	p  findingFields
}

// findingFields is the JSON form of a Finding, without the ID.
type findingFields struct {
	DetectorID      string        `json:"detectorId"`
	DetectorVersion string        `json:"detectorVersion"`
	Category        Category      `json:"category"`
	Severity        Severity      `json:"severity"`
	Score           Score         `json:"score"`
	ChainID         uint64        `json:"chainId"`
	BlockNumber     uint64        `json:"blockNumber"`
	BlockHash       common.Hash   `json:"blockHash"`
	Subject         string        `json:"subject"`
	RuleKey         string        `json:"ruleKey"`
	Evidence        []EvidenceRef `json:"evidence"`
	OmittedEvidence uint          `json:"omittedEvidence,omitempty"`
}

// NewFinding checks p and makes a Finding of it. The evidence is copied,
// sorted by kind, block hash and key, and listed once each.
func NewFinding(p FindingParams) (Finding, error) {
	switch {
	case p.DetectorID == "" || p.DetectorVersion == "":
		return Finding{}, ErrMissingDetector
	case !validText(p.DetectorID, p.DetectorVersion, p.RuleKey):
		return Finding{}, ErrInvalidText
	case !p.Category.valid():
		return Finding{}, fmt.Errorf("%w: category %q", ErrUnknownValue, p.Category)
	case !p.Severity.valid():
		return Finding{}, fmt.Errorf("%w: severity %q", ErrUnknownValue, p.Severity)
	case p.ChainID == 0:
		return Finding{}, ErrMissingChainID
	case p.BlockNumber == nil:
		return Finding{}, ErrMissingBlockNumber
	case p.BlockHash == (common.Hash{}):
		return Finding{}, ErrMissingBlockHash
	}
	for _, r := range p.Evidence {
		if !r.valid() {
			return Finding{}, fmt.Errorf("%w: kind %q, key %q", ErrEvidence, r.Kind, r.Key)
		}
	}
	evidence := append([]EvidenceRef{}, p.Evidence...)
	slices.SortFunc(evidence, compareEvidence)
	evidence = slices.Compact(evidence)

	id := newID(
		[]byte(p.DetectorID),
		[]byte(p.DetectorVersion),
		binary.BigEndian.AppendUint64(nil, p.ChainID),
		p.BlockHash[:],
		[]byte(p.Subject.value),
		[]byte(p.RuleKey),
	)
	return Finding{id: id, p: findingFields{
		DetectorID: p.DetectorID, DetectorVersion: p.DetectorVersion,
		Category: p.Category, Severity: p.Severity, Score: p.Score,
		ChainID: p.ChainID, BlockNumber: *p.BlockNumber, BlockHash: p.BlockHash,
		Subject: p.Subject.value, RuleKey: p.RuleKey, Evidence: evidence, OmittedEvidence: p.OmittedEvidence,
	}}, nil
}

// ID returns the finding's identifier.
func (f Finding) ID() ID { return f.id }

// DetectorID returns the id of the detector that made the finding.
func (f Finding) DetectorID() string { return f.p.DetectorID }

// DetectorVersion returns the version of that detector.
func (f Finding) DetectorVersion() string { return f.p.DetectorVersion }

// Category returns the finding's category.
func (f Finding) Category() Category { return f.p.Category }

// Severity returns the finding's severity.
func (f Finding) Severity() Severity { return f.p.Severity }

// Score returns the finding's score.
func (f Finding) Score() Score { return f.p.Score }

// ChainID returns the chain of the block.
func (f Finding) ChainID() uint64 { return f.p.ChainID }

// BlockNumber returns the height of the block.
func (f Finding) BlockNumber() uint64 { return f.p.BlockNumber }

// BlockHash returns the hash of the block.
func (f Finding) BlockHash() common.Hash { return f.p.BlockHash }

// Subject returns the subject in hex, or "" for a finding about the block.
func (f Finding) Subject() string { return f.p.Subject }

// RuleKey returns the finding's rule key.
func (f Finding) RuleKey() string { return f.p.RuleKey }

// OmittedEvidence returns the number of references left out of Evidence.
func (f Finding) OmittedEvidence() uint { return f.p.OmittedEvidence }

// Evidence returns a copy of the evidence, sorted.
func (f Finding) Evidence() []EvidenceRef { return slices.Clone(f.p.Evidence) }

// UnmarshalJSON refuses: only NewFinding makes a Finding.
func (f *Finding) UnmarshalJSON([]byte) error {
	return errors.New("a finding is made by NewFinding, not decoded")
}

// MarshalJSON writes the finding with its ID. Equal findings give equal
// bytes.
func (f Finding) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		ID ID `json:"id"`
		findingFields
	}{f.id, f.p})
}
