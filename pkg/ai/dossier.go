package ai

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The read limits of a dossier.
const (
	// activityWindow is the entries of the address index an address dossier
	// reads.
	activityWindow = 100
	maxRecent      = 20
	// dossierTransferWindow is the newest transfers read each way, of each
	// token standard, from a relational store.
	dossierTransferWindow = 50
	maxTokens             = 10
	maxTxTransfers        = 100
	maxAnomalies          = 20
	// The bytes of a name or symbol an answer holds, so that the text of one
	// contract cannot push the rest out of it.
	maxNameBytes   = 128
	maxSymbolBytes = 64
	// maxDossierCalls and maxDossierRows bound what one dossier reads from
	// the store, whatever the history of its subject: the window three times
	// (entries, transactions, receipts), four transfer lists, the metadata of
	// the tokens and a few single records. A receipt carries all its logs, so
	// the rows are no bound on bytes.
	maxDossierCalls = 13 + maxTokens
	maxDossierRows  = 3*(activityWindow+1) + 4*dossierTransferWindow + maxTokens + 10
)

// The priorities of the items: the higher is kept longer, and of two equal
// ones the earlier.
const (
	priorityRecent = iota + 1
	priorityTransfer
	priorityToken
	priorityAnomaly
	priorityContract
	prioritySummary
)

// report collects a dossier before the budget cuts its items.
type report struct {
	sections []SectionState
	items    []Ranked[Item]
}

func (r *report) available(name SectionName, omitted int) {
	r.sections = append(r.sections, SectionState{Name: name, Available: true, Omitted: omitted})
}

func (r *report) unavailable(name SectionName, reason Reason) {
	r.sections = append(r.sections, SectionState{Name: name, Reason: reason})
}

func (r *report) add(priority int, item Item) {
	r.items = append(r.items, Ranked[Item]{Priority: priority, Value: item})
}

// Dossier sums up an address or a transaction. Its items fit budget bytes of
// JSON, moved into MinBudget to MaxBudget: whole items are dropped, the least
// important first (see Marshal). The same store content gives the same
// answer. It reads a bounded number of records and counts no history.
func (f *Facade) Dossier(ctx context.Context, subject Subject, budget int) (*Dossier, error) {
	switch {
	case subject.address == nil && subject.tx == nil:
		return nil, fmt.Errorf("%w: no subject", ErrInvalidRequest)
	case subject.tx != nil && *subject.tx == (common.Hash{}):
		return nil, fmt.Errorf("%w: zero transaction hash", ErrInvalidRequest)
	}
	var out *Dossier
	err := f.read(ctx, func(ctx context.Context, v view) error {
		d := &Dossier{SubjectKind: SubjectAddress, Height: v.height, Snapshot: v.snapshot}
		var r report
		var err error
		if subject.tx != nil {
			hash := *subject.tx
			d.SubjectKind, d.Transaction = SubjectTransaction, &hash
			err = f.transaction(ctx, v, hash, &r)
		} else {
			address := *subject.address
			d.Address = &address
			err = f.address(ctx, v, address, &r)
		}
		if err != nil {
			return err
		}
		_, chosen, err := choose(budget, r.items)
		if err != nil {
			return err
		}
		d.Sections = r.sections
		d.Items = make([]Item, 0, len(chosen))
		for _, i := range chosen {
			d.Items = append(d.Items, r.items[i].Value)
		}
		d.DroppedItems = len(r.items) - len(chosen)
		d.Truncated = d.DroppedItems > 0
		out = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// tokenSum adds up the transfers of one token.
type tokenSum struct {
	address   common.Address
	transfers int
	in, out   big.Int
	nftIn     int
	nftOut    int
}

func (f *Facade) address(ctx context.Context, v view, addr common.Address, r *report) error {
	states, err := f.features(ctx)
	if err != nil {
		return err
	}
	if err := f.balance(ctx, v, states, addr, r); err != nil {
		return err
	}

	creation, err := f.creation(ctx, addr, v.height)
	if err != nil {
		return err
	}
	var w window
	idx, supported := f.store.(port.AddressTransactionsNewestFirst)
	reason := Reason("")
	switch {
	case !supported:
		reason = ReasonNotSupported
		r.unavailable(SectionActivity, reason)
	case !states[featureAddressIndex].Complete():
		reason = ReasonIncomplete
		r.unavailable(SectionActivity, reason)
	default:
		if w, err = f.addressWindow(ctx, idx, addr, creation, v.height); err != nil {
			return err
		}
		r.available(SectionActivity, w.missing)
		r.add(prioritySummary, Item{Kind: ItemActivity, Activity: activity(w, addr)})
	}

	if err := f.contract(ctx, v, addr, creation, r); err != nil {
		return err
	}
	if err := f.anomalies(ctx, v, anomaly.AddressSubject(addr), r); err != nil {
		return err
	}
	if err := f.addressTokens(ctx, v, states, addr, w, reason, r); err != nil {
		return err
	}
	for _, e := range w.all()[:min(len(w.all()), maxRecent)] {
		r.add(priorityRecent, Item{Kind: ItemRecent, Recent: recent(e, addr)})
	}
	return nil
}

// addressWindow reads the last entries of addr's index and, apart from them,
// the transaction that created addr, which the index does not list.
func (f *Facade) addressWindow(ctx context.Context, idx port.AddressTransactionsNewestFirst, addr common.Address,
	creation *port.ContractCreation, height uint64) (window, error) {
	hashes, more, err := f.listWindow(ctx, idx, addr, activityWindow)
	if err != nil {
		return window{}, err
	}
	apart := creation != nil && !slices.Contains(hashes, creation.TransactionHash)
	if apart {
		hashes = append(hashes, creation.TransactionHash)
	}
	w, err := f.readRecords(ctx, hashes, height, false)
	if err != nil {
		return w, err
	}
	w.more = more
	if last := len(w.txs) - 1; apart && last >= 0 && w.txs[last].tx.Hash == creation.TransactionHash {
		e := w.txs[last]
		w.txs = w.txs[:last]
		// Counted only when its receipt says it created addr.
		if to := recipient(e); to != nil && *to == addr {
			w.creation = &e
		}
	}
	return w, nil
}

// all is the window's transactions and the creation, newest first.
func (w window) all() []indexedTx {
	if w.creation == nil {
		return w.txs
	}
	at := slices.IndexFunc(w.txs, func(e indexedTx) bool { return e.block < w.creation.block })
	if at < 0 {
		at = len(w.txs)
	}
	return slices.Insert(slices.Clone(w.txs), at, *w.creation)
}

// addressTokens adds the tokens of an account. A relational store lists the
// newest transfers to and from it; otherwise, or when that query times out,
// they are the logs of the window w, which is not available for reason.
func (f *Facade) addressTokens(ctx context.Context, v view, states map[string]port.FeatureState, addr common.Address,
	w window, reason Reason, r *report) error {
	section := SectionState{Name: SectionTokens, Available: true}
	sums := map[common.Address]*tokenSum{}
	relational, ok := f.store.(port.RelationalReader)
	if ok && states[featureTokenTransfers].Complete() {
		more, err := transferSums(ctx, relational, addr, v.height, sums)
		if err == nil {
			section.Source, section.Limit, section.More = SourceTransfers, dossierTransferWindow, more
			return f.tokens(ctx, sums, true, section, r)
		}
		if !errors.Is(err, port.ErrQueryTimeout) {
			return err
		}
		clear(sums)
		section.Reason = ReasonTimeout
	}
	if reason != "" {
		if section.Reason != "" {
			reason = section.Reason
		}
		r.unavailable(SectionTokens, reason)
		return nil
	}
	section.Source, section.Limit, section.More = SourceReceipts, activityWindow, w.more
	for _, e := range w.all() {
		if e.receipt == nil {
			continue
		}
		for _, log := range e.receipt.Logs {
			// An amount of zero moves nothing, as in the queries.
			if t, value, ok := f.tokenTransfer(log); ok && (value == nil || value.Sign() > 0) {
				count(sums, addr, t.Token, t.From, t.To, value)
			}
		}
	}
	return f.tokens(ctx, sums, true, section, r)
}

// transferSums adds the newest transfers to and from addr, ERC-20 and
// ERC-721, and reports whether a list goes on.
func transferSums(ctx context.Context, relational port.RelationalReader, addr common.Address, height uint64,
	sums map[common.Address]*tokenSum) (bool, error) {
	more := false
	for _, standard := range []struct {
		table, amount string
		single        bool
	}{{table: tableERC20, amount: "value"}, {table: tableERC721, amount: "token_id", single: true}} {
		for _, sent := range []bool{true, false} {
			list, goesOn, err := queryTransfers(ctx, relational,
				transferSpec(standard.table, standard.amount, addr, sent, 0, height, dossierTransferWindow))
			if err != nil {
				return false, err
			}
			more = more || goesOn
			for _, t := range list {
				if !sent && t.from == addr {
					continue // in the list of what addr sent
				}
				value := t.amount
				if standard.single {
					value = nil
				}
				count(sums, addr, t.token, t.from, t.to, value)
			}
		}
	}
	return more, nil
}

// count adds a transfer of token to the sums of addr, if addr is a side of
// it. A nil value is a single token.
func count(sums map[common.Address]*tokenSum, addr, token, from, to common.Address, value *big.Int) {
	if from != addr && to != addr {
		return
	}
	sum := sumOf(sums, token)
	sum.transfers++
	if to == addr {
		if value == nil {
			sum.nftIn++
		} else {
			sum.in.Add(&sum.in, value)
		}
	}
	if from == addr {
		if value == nil {
			sum.nftOut++
		} else {
			sum.out.Add(&sum.out, value)
		}
	}
}

func sumOf(sums map[common.Address]*tokenSum, token common.Address) *tokenSum {
	sum := sums[token]
	if sum == nil {
		sum = &tokenSum{address: token}
		sums[token] = sum
	}
	return sum
}

// tokens adds the tokens with the most transfers, with their metadata.
// withSums says that the counts and amounts are those of an account.
func (f *Facade) tokens(ctx context.Context, sums map[common.Address]*tokenSum, withSums bool, section SectionState, r *report) error {
	ranked := make([]*tokenSum, 0, len(sums))
	for _, sum := range sums {
		ranked = append(ranked, sum)
	}
	slices.SortFunc(ranked, func(a, b *tokenSum) int {
		return cmp.Or(cmp.Compare(b.transfers, a.transfers), bytes.Compare(a.address[:], b.address[:]))
	})
	section.Omitted = max(len(ranked)-maxTokens, 0)
	ranked = ranked[:len(ranked)-section.Omitted]
	metadata, _ := f.store.(metadataReader)
	for _, sum := range ranked {
		token := &Token{Address: sum.address}
		if withSums {
			token.Transfers, token.NFTsIn, token.NFTsOut = sum.transfers, sum.nftIn, sum.nftOut
			token.In, token.Out = amount(&sum.in), amount(&sum.out)
		}
		if metadata != nil {
			var m *port.TokenMetadata
			err := f.query(ctx, func(ctx context.Context) (err error) {
				m, err = metadata.GetTokenMetadata(ctx, sum.address)
				return err
			})
			switch {
			case errors.Is(err, port.ErrNotFound):
			case err != nil:
				return fmt.Errorf("read token metadata: %w", err)
			default:
				name, symbol := newUntrusted(m.Name, maxNameBytes), newUntrusted(m.Symbol, maxSymbolBytes)
				token.Standard, token.Name, token.Symbol = m.Standard, &name, &symbol
				if m.IsERC20() {
					decimals := m.Decimals
					token.Decimals = &decimals
				}
			}
		}
		r.add(priorityToken, Item{Kind: ItemToken, Token: token})
	}
	r.sections = append(r.sections, section)
	return nil
}

func activity(w window, addr common.Address) *Activity {
	a := &Activity{Window: Window{Limit: activityWindow, Transactions: len(w.txs), More: w.more},
		IncludesCreation: w.creation != nil}
	var sent, received big.Int
	others := map[common.Address]bool{}
	for i, e := range w.txs {
		if i == 0 {
			a.Window.FromBlock, a.Window.ToBlock = e.block, e.block
		}
		a.Window.FromBlock, a.Window.ToBlock = min(a.Window.FromBlock, e.block), max(a.Window.ToBlock, e.block)
	}
	for _, e := range w.all() {
		failed := e.receipt != nil && e.receipt.Status != model.ReceiptStatusSuccessful
		if failed {
			a.Failed++
		}
		// Value moves only with a receipt that says so.
		moved := e.succeeded() && e.tx.Value != nil
		to := recipient(e)
		if e.tx.From == addr {
			a.Sent++
			if moved {
				sent.Add(&sent, e.tx.Value)
			}
			if to != nil && *to != addr {
				others[*to] = true
			}
		}
		if to != nil && *to == addr {
			a.Received++
			if moved {
				received.Add(&received, e.tx.Value)
			}
			if e.tx.From != addr {
				others[e.tx.From] = true
			}
		}
	}
	a.ValueSent, a.ValueReceived, a.Counterparties = amount(&sent), amount(&received), len(others)
	return a
}

func recent(e indexedTx, addr common.Address) *RecentTransaction {
	out := &RecentTransaction{Hash: e.tx.Hash, Block: e.block, Flag: FlagRelated, Value: amount(e.tx.Value), Status: txStatus(e.receipt)}
	to := recipient(e)
	received := to != nil && *to == addr
	var other *common.Address
	switch {
	case e.tx.From == addr && received:
		out.Flag = FlagSelf
	case e.tx.From == addr:
		out.Flag, other = FlagSent, to
	case received:
		out.Flag, other = FlagReceived, &e.tx.From
	}
	if other != nil {
		counterparty := *other
		out.Counterparty = &counterparty
	}
	return out
}

func txStatus(receipt *model.Receipt) TxStatus {
	switch {
	case receipt == nil:
		return ""
	case receipt.Status == model.ReceiptStatusSuccessful:
		return StatusSuccess
	}
	return StatusFailed
}

// balance adds the native balance. It is read only where the store has
// recorded one: asking a store for an account without a record answers zero,
// and may ask the node for a genesis allocation.
func (f *Facade) balance(ctx context.Context, v view, states map[string]port.FeatureState, addr common.Address, r *report) error {
	reader, ok := f.store.(balanceReader)
	if !ok {
		r.unavailable(SectionBalance, ReasonNotSupported)
		return nil
	}
	// The execution journal answers at a height and says what it does not
	// cover; it keeps no feature state and no balance records.
	height := v.height
	if !f.executionMode() {
		records, ok := f.store.(port.BalanceRecordChecker)
		if !ok {
			r.unavailable(SectionBalance, ReasonNotSupported)
			return nil
		}
		if !states[featureNativeBalance].Complete() {
			r.unavailable(SectionBalance, ReasonIncomplete)
			return nil
		}
		var recorded bool
		err := f.query(ctx, func(ctx context.Context) (err error) {
			recorded, err = records.HasBalanceRecord(ctx, addr)
			return err
		})
		if err != nil {
			return fmt.Errorf("read the balance record: %w", err)
		}
		if !recorded {
			r.unavailable(SectionBalance, ReasonNotRecorded)
			return nil
		}
		// The latest balance is one record; an earlier height would be a
		// walk over the account's history.
		height = 0
	}
	var balance *big.Int
	err := f.query(ctx, func(ctx context.Context) (err error) {
		balance, err = reader.GetAddressBalance(ctx, addr, height)
		return err
	})
	switch {
	case errors.Is(err, port.ErrExecutionCoverage):
		r.unavailable(SectionBalance, ReasonCoverage)
	case errors.Is(err, port.ErrNotFound):
		r.unavailable(SectionBalance, ReasonNotRecorded)
	case err != nil:
		return fmt.Errorf("read the balance: %w", err)
	default:
		r.available(SectionBalance, 0)
		r.add(prioritySummary, Item{Kind: ItemBalance, Balance: &Balance{Amount: amount(balance)}})
	}
	return nil
}

// contract adds the recorded creation and source verification of addr;
// creation is its record, nil without one.
func (f *Facade) contract(ctx context.Context, v view, addr common.Address, creation *port.ContractCreation, r *report) error {
	_, hasCreations := f.store.(creationReader)
	verifications, hasVerifications := f.store.(verificationReader)
	if !hasCreations && !hasVerifications {
		r.unavailable(SectionContract, ReasonNotSupported)
		return nil
	}
	out := &Contract{Address: addr}
	found := false
	if creation != nil {
		creator, tx, block := creation.Creator, creation.TransactionHash, creation.BlockNumber
		out.Creator, out.CreationTx, out.CreationBlock, found = &creator, &tx, &block, true
	}
	if hasVerifications {
		var c *port.ContractVerification
		err := f.query(ctx, func(ctx context.Context) (err error) {
			c, err = verifications.GetContractVerification(ctx, addr)
			return err
		})
		switch {
		case errors.Is(err, port.ErrNotFound):
		case err != nil:
			return fmt.Errorf("read the contract verification: %w", err)
		case c.IsVerified:
			name := newUntrusted(c.Name, maxNameBytes)
			out.Verification, out.Name, found = port.MatchGrade(c.MatchGrade.APIValue()), &name, true
		}
	}
	if !found {
		r.unavailable(SectionContract, ReasonNotRecorded)
		return nil
	}
	r.available(SectionContract, 0)
	r.add(priorityContract, Item{Kind: ItemContract, Contract: out})
	return nil
}

func (f *Facade) anomalies(ctx context.Context, v view, subject anomaly.Subject, r *report) error {
	if f.opts.Anomalies == nil {
		r.unavailable(SectionAnomalies, ReasonNoReader)
		return nil
	}
	var found []anomaly.Finding
	err := f.query(ctx, func(ctx context.Context) (err error) {
		found, err = f.opts.Anomalies.RecentAnomalies(ctx, subject, v.height, maxAnomalies)
		return err
	})
	if err != nil {
		return fmt.Errorf("read anomalies: %w", err)
	}
	// The order and the limit hold whatever the reader does.
	found = slices.Clone(found)
	slices.SortFunc(found, func(a, b anomaly.Finding) int {
		x, y := a.ID(), b.ID()
		return cmp.Or(cmp.Compare(b.BlockNumber(), a.BlockNumber()), bytes.Compare(x[:], y[:]))
	})
	found = slices.DeleteFunc(found, func(a anomaly.Finding) bool { return a.BlockNumber() > v.height })
	omitted := max(len(found)-maxAnomalies, 0)
	for _, a := range found[:len(found)-omitted] {
		r.add(priorityAnomaly, Item{Kind: ItemAnomaly, Anomaly: &Finding{
			ID: Code(a.ID().String()), Detector: Code(a.DetectorID()), Category: a.Category(), Severity: a.Severity(),
			Score: Code(a.Score().String()), Block: a.BlockNumber(), BlockHash: a.BlockHash(),
		}})
	}
	r.available(SectionAnomalies, omitted)
	return nil
}

func (f *Facade) transaction(ctx context.Context, v view, hash common.Hash, r *report) error {
	var tx *model.Transaction
	var location *port.TxLocation
	err := f.query(ctx, func(ctx context.Context) (err error) {
		tx, location, err = f.store.GetTransaction(ctx, hash)
		return err
	})
	if errors.Is(err, port.ErrNotFound) || err == nil && location.BlockHeight > v.height {
		r.unavailable(SectionTransaction, ReasonNotRecorded)
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the transaction: %w", err)
	}
	var receipt *model.Receipt
	err = f.query(ctx, func(ctx context.Context) (err error) {
		receipt, err = f.store.GetReceipt(ctx, hash)
		return err
	})
	if errors.Is(err, port.ErrNotFound) {
		receipt = nil
	} else if err != nil {
		return fmt.Errorf("read the receipt: %w", err)
	}
	receipt = receiptOf(receipt, location)

	out := &Transaction{Hash: hash, Block: location.BlockHeight, Index: location.TxIndex, Type: tx.Type, Nonce: tx.Nonce,
		From: tx.From, Value: amount(tx.Value), Status: txStatus(receipt)}
	if tx.To != nil {
		to := *tx.To
		out.To = &to
	}
	if len(tx.Input) >= 4 && tx.To != nil {
		out.Selector = Code(hexutil.Encode(tx.Input[:4]))
	}
	target := out.To
	if receipt != nil {
		out.GasUsed, out.Logs = receipt.GasUsed, len(receipt.Logs)
		if price := receipt.EffectiveGasPrice; price != nil {
			out.GasPrice = amount(price)
			out.Fee = amount(new(big.Int).Mul(price, new(big.Int).SetUint64(receipt.GasUsed)))
		}
		if tx.To == nil && receipt.ContractAddress != nil && receipt.Status == model.ReceiptStatusSuccessful {
			created := *receipt.ContractAddress
			out.Created, target = &created, &created
		}
	}
	r.available(SectionTransaction, 0)
	r.add(prioritySummary, Item{Kind: ItemTransaction, Transaction: out})

	if target != nil {
		creation, err := f.creation(ctx, *target, v.height)
		if err != nil {
			return err
		}
		if err := f.contract(ctx, v, *target, creation, r); err != nil {
			return err
		}
	}
	if err := f.anomalies(ctx, v, anomaly.TransactionSubject(hash), r); err != nil {
		return err
	}
	if receipt == nil {
		r.unavailable(SectionTransfers, ReasonNotRecorded)
		r.unavailable(SectionTokens, ReasonNotRecorded)
		return nil
	}
	sums := map[common.Address]*tokenSum{}
	added, omitted := 0, 0
	for _, log := range receipt.Logs {
		t, _, ok := f.tokenTransfer(log)
		if !ok {
			continue
		}
		sumOf(sums, t.Token).transfers++
		if added == maxTxTransfers {
			omitted++
			continue
		}
		added++
		r.add(priorityTransfer, Item{Kind: ItemTransfer, Transfer: &t})
	}
	r.available(SectionTransfers, omitted)
	return f.tokens(ctx, sums, false, SectionState{Name: SectionTokens, Available: true}, r)
}
