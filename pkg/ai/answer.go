package ai

import (
	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Every string in an answer is Untrusted or one of the types below and of
// anomaly.Category, anomaly.Severity, port.MatchGrade and
// port.TokenStandard, whose values the program makes itself
// (TestAnswerTypes).
type (
	// Amount is a whole number in decimal, in the base units of its asset.
	Amount string
	// Code is a fixed name or hex the program writes: a finding id, a
	// detector, a score, a method selector.
	Code string
	// SubjectKind says what a dossier is about.
	SubjectKind string
	// ItemKind says which field of an Item is set.
	ItemKind string
	// SectionName names a part of an answer.
	SectionName string
	// Reason says why a part of an answer is not available.
	Reason string
	// Flag is how an account takes part in a transaction.
	Flag string
	// TxStatus is the outcome of a transaction.
	TxStatus string
	// Source says what a section was read from.
	Source string
)

// The kinds of subject.
const (
	SubjectAddress     SubjectKind = "address"
	SubjectTransaction SubjectKind = "transaction"
)

// The kinds of item.
const (
	ItemBalance     ItemKind = "balance"
	ItemActivity    ItemKind = "activity"
	ItemTransaction ItemKind = "transaction"
	ItemContract    ItemKind = "contract"
	ItemAnomaly     ItemKind = "anomaly"
	ItemToken       ItemKind = "token"
	ItemTransfer    ItemKind = "token_transfer"
	ItemRecent      ItemKind = "recent_transaction"
)

// The sections of an answer.
const (
	SectionBalance     SectionName = "balance"
	SectionActivity    SectionName = "activity"
	SectionTokens      SectionName = "tokens"
	SectionContract    SectionName = "contract"
	SectionAnomalies   SectionName = "anomalies"
	SectionTransaction SectionName = "transaction"
	SectionTransfers   SectionName = "token_transfers"
	SectionNative      SectionName = "native_transfers"
)

// The reasons a section is not available. Nothing is asked of a node, so
// what the store cannot answer stays unanswered.
const (
	// ReasonNotSupported is a store that does not keep this.
	ReasonNotSupported Reason = "not_supported_by_store"
	// ReasonIncomplete is an indexing feature that does not cover every
	// indexed block.
	ReasonIncomplete Reason = "feature_incomplete"
	// ReasonNotRecorded is a store without a record for the subject.
	ReasonNotRecorded Reason = "not_recorded"
	// ReasonNoReader is a source that was not given to the facade.
	ReasonNoReader Reason = "no_reader"
	// ReasonCoverage is a height outside what the execution state covers.
	ReasonCoverage Reason = "outside_coverage"
	// ReasonTimeout is a query the storage ended for running too long.
	ReasonTimeout Reason = "query_timeout"
)

// The sources of the token list of an address.
const (
	// SourceReceipts is the logs of the transactions in the activity window.
	// Transfers to the account in other transactions are not in it.
	SourceReceipts Source = "window_receipts"
	// SourceTransfers is the newest indexed transfers to and from the
	// account, whoever sent the transaction.
	SourceTransfers Source = "newest_transfers"
)

// The parts an account can take in a transaction.
const (
	FlagSent     Flag = "sent"
	FlagReceived Flag = "received"
	FlagSelf     Flag = "self"
	// FlagRelated is indexed under the account without being its sender or
	// recipient, such as a fee payer.
	FlagRelated Flag = "related"
)

// The outcomes of a transaction.
const (
	StatusSuccess TxStatus = "success"
	StatusFailed  TxStatus = "failed"
)

// SectionState says whether a part of an answer could be read.
type SectionState struct {
	Name      SectionName `json:"name"`
	Available bool        `json:"available"`
	// Reason says why the section is not available, why a part of it is
	// missing, or why it was read from its second source.
	Reason Reason `json:"reason,omitempty"`
	// Source, Limit and More name what numbers are taken over: the source,
	// the entries read of it (each way, for transfers) and whether it goes
	// on. The activity names its window itself.
	Source Source `json:"source,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	More   bool   `json:"more,omitempty"`
	// Omitted counts entries of the section that a read limit left out,
	// before the byte budget.
	Omitted int `json:"omitted,omitempty"`
}

// Window names the part of a history that numbers are taken over: the last
// Limit transactions put in the address index.
type Window struct {
	Limit int `json:"limit"`
	// Transactions counts those of the window that are at or below the
	// answer's height.
	Transactions int    `json:"transactions"`
	FromBlock    uint64 `json:"from_block"`
	ToBlock      uint64 `json:"to_block"`
	// More says that the history goes on past the window.
	More bool `json:"more"`
}

// Balance is the native balance of an account.
type Balance struct {
	Amount Amount `json:"amount"`
}

// Activity sums up the window of an account's history. Values count
// successful transactions only and not transfers inside a call.
type Activity struct {
	// IncludesCreation says that the numbers below also count the transaction
	// that created the account, which is not one of the window.
	IncludesCreation bool   `json:"includes_creation,omitempty"`
	Window           Window `json:"window"`
	Sent             int    `json:"sent"`
	Received         int    `json:"received"`
	Failed           int    `json:"failed"`
	ValueSent        Amount `json:"value_sent"`
	ValueReceived    Amount `json:"value_received"`
	Counterparties   int    `json:"counterparties"`
}

// RecentTransaction is one transaction of the window, newest first.
type RecentTransaction struct {
	Hash         common.Hash     `json:"hash"`
	Block        uint64          `json:"block"`
	Flag         Flag            `json:"flag"`
	Counterparty *common.Address `json:"counterparty,omitempty"`
	Value        Amount          `json:"value,omitempty"`
	Status       TxStatus        `json:"status,omitempty"`
}

// Token is a token whose transfers are in the answer. In an address dossier
// the counts and amounts are over the source of the tokens section; they are
// not a holding.
type Token struct {
	Address  common.Address     `json:"address"`
	Standard port.TokenStandard `json:"standard,omitempty"`
	Name     *Untrusted         `json:"name,omitempty"`
	Symbol   *Untrusted         `json:"symbol,omitempty"`
	// Decimals is nil when the store has no metadata of the token.
	Decimals *uint8 `json:"decimals,omitempty"`
	// Transfers counts the transfers to or from the account.
	Transfers int    `json:"transfers,omitempty"`
	In        Amount `json:"in,omitempty"`
	Out       Amount `json:"out,omitempty"`
	NFTsIn    int    `json:"nfts_in,omitempty"`
	NFTsOut   int    `json:"nfts_out,omitempty"`
}

// Transfer is a token Transfer log of a transaction.
type Transfer struct {
	LogIndex uint           `json:"log_index"`
	Token    common.Address `json:"token"`
	From     common.Address `json:"from"`
	To       common.Address `json:"to"`
	Amount   Amount         `json:"amount,omitempty"`
	TokenID  Amount         `json:"token_id,omitempty"`
}

// Contract is what the store records about an account that is a contract.
type Contract struct {
	Address       common.Address  `json:"address"`
	Creator       *common.Address `json:"creator,omitempty"`
	CreationTx    *common.Hash    `json:"creation_tx,omitempty"`
	CreationBlock *uint64         `json:"creation_block,omitempty"`
	// Verification is what a source verification rests on, nil when the
	// store has no record of one.
	Verification port.MatchGrade `json:"verification,omitempty"`
	Name         *Untrusted      `json:"name,omitempty"`
}

// Finding is an anomaly reported about the subject.
type Finding struct {
	ID        Code             `json:"id"`
	Detector  Code             `json:"detector"`
	Category  anomaly.Category `json:"category"`
	Severity  anomaly.Severity `json:"severity"`
	Score     Code             `json:"score"`
	Block     uint64           `json:"block"`
	BlockHash common.Hash      `json:"block_hash"`
}

// Transaction sums up one transaction. The fields of the receipt are absent
// when the store has none.
type Transaction struct {
	Hash     common.Hash     `json:"hash"`
	Block    uint64          `json:"block"`
	Index    uint64          `json:"index"`
	Type     uint8           `json:"type"`
	Nonce    uint64          `json:"nonce"`
	From     common.Address  `json:"from"`
	To       *common.Address `json:"to,omitempty"`
	Value    Amount          `json:"value,omitempty"`
	Selector Code            `json:"method_selector,omitempty"`
	Status   TxStatus        `json:"status,omitempty"`
	GasUsed  uint64          `json:"gas_used,omitempty"`
	GasPrice Amount          `json:"effective_gas_price,omitempty"`
	Fee      Amount          `json:"execution_fee,omitempty"`
	Created  *common.Address `json:"created_contract,omitempty"`
	Logs     int             `json:"logs,omitempty"`
}

// Item is one entry of a dossier. Kind names the one field that is set.
type Item struct {
	Kind        ItemKind           `json:"kind"`
	Balance     *Balance           `json:"balance,omitempty"`
	Activity    *Activity          `json:"activity,omitempty"`
	Transaction *Transaction       `json:"transaction,omitempty"`
	Contract    *Contract          `json:"contract,omitempty"`
	Anomaly     *Finding           `json:"anomaly,omitempty"`
	Token       *Token             `json:"token,omitempty"`
	Transfer    *Transfer          `json:"token_transfer,omitempty"`
	Recent      *RecentTransaction `json:"recent_transaction,omitempty"`
}

// Dossier is the answer about one address or transaction.
type Dossier struct {
	SubjectKind SubjectKind     `json:"subject_kind"`
	Address     *common.Address `json:"address,omitempty"`
	Transaction *common.Hash    `json:"transaction,omitempty"`
	// Height is the latest indexed block when the reads began.
	Height uint64 `json:"height"`
	// Snapshot says that the store gave one generation to every read.
	// Without it, a read may see blocks written after Height, or find blocks
	// at or below it replaced by a reorganization while the request read;
	// lists are still cut at Height, the balance is the latest recorded one.
	Snapshot     bool           `json:"snapshot"`
	Sections     []SectionState `json:"sections"`
	Items        []Item         `json:"items"`
	Truncated    bool           `json:"truncated"`
	DroppedItems int            `json:"dropped_items"`
}
