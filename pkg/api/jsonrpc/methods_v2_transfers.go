package jsonrpc

// The idx_* methods about ERC-20 and ERC-721 transfers, which the
// token.transfers feature reads from Transfer logs: three topics make an
// ERC-20 transfer, four an ERC-721 one. A chain's native coin contract is left
// out, its transfers being native value moves.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The names of the methods of this file.
const (
	methodIdxGetERC20Transfer    = "idx_getERC20Transfer"
	methodIdxListERC20Transfers  = "idx_listERC20Transfers"
	methodIdxGetERC721Transfer   = "idx_getERC721Transfer"
	methodIdxListERC721Transfers = "idx_listERC721Transfers"
	methodIdxGetERC721Owner      = "idx_getERC721Owner"
)

// The names of their params.
const (
	idxLogIndex = "logIndex"
	idxToken    = "token"
	idxFrom     = "from"
	idxTo       = "to"
	idxTokenID  = "tokenId"
)

// transferSelectors are the exclusive selectors of the transfer lists.
var transferSelectors = []string{idxToken, idxFrom, idxTo}

// transfersFeature is the feature that writes the transfers and the owners
// (internal/features/token), which the API does not link.
const transfersFeature = "token.transfers"

// The names of the shared shapes of this file.
const (
	shapeERC20Transfer  = "ERC20Transfer"
	shapeERC721Transfer = "ERC721Transfer"
)

// errShortPage means a store left an element out of a page.
var errShortPage = errors.New("jsonrpc: the store left an element out of a page")

// wholePage reports whether a page holds what the store's index names. A page
// with a next one is full, so a shorter one lost an element.
func wholePage(got int, next string, page port.Page) bool {
	return next == "" || got >= page.Limit
}

// featureReader returns the address index when the named feature covers every
// indexed block.
func (h *Handler) featureReader(ctx context.Context, feature string) (port.AddressIndexReader, *Error) {
	index, ok := h.storage.(port.AddressIndexReader)
	if !ok {
		return nil, IndexIncompleteError(feature)
	}
	return index, RequireFeature(ctx, MethodDeps{Storage: h.storage, Logger: h.logger}, feature)
}

// listedTransfer is an encoded transfer of a list.
type listedTransfer interface {
	// party returns the address a selector names.
	party(selector string) string
}

func (t idxERC20Transfer) party(selector string) string {
	return partyOf(selector, t.Token, t.From, t.To)
}

func (t idxERC721Transfer) party(selector string) string {
	return partyOf(selector, t.Token, t.From, t.To)
}

func partyOf(selector, token, from, to string) string {
	switch selector {
	case idxToken:
		return token
	case idxFrom:
		return from
	}
	return to
}

// idxERC20Transfer is an ERC-20 transfer.
type idxERC20Transfer struct {
	Token           string `json:"token"`
	From            string `json:"from"`
	To              string `json:"to"`
	Value           string `json:"value"`
	TransactionHash string `json:"transactionHash"`
	BlockNumber     string `json:"blockNumber"`
	LogIndex        string `json:"logIndex"`
	Timestamp       string `json:"timestamp"`
}

func erc20Of(t *port.ERC20Transfer) (idxERC20Transfer, error) {
	if t == nil || t.Value == nil {
		return idxERC20Transfer{}, errors.New("an ERC-20 transfer has no value")
	}
	return idxERC20Transfer{
		Token: LowerAddress(t.ContractAddress), From: LowerAddress(t.From), To: LowerAddress(t.To),
		Value: SignedQuantity(t.Value), TransactionHash: t.TransactionHash.Hex(),
		BlockNumber: Quantity(t.BlockNumber), LogIndex: Quantity(uint64(t.LogIndex)), Timestamp: Quantity(t.Timestamp),
	}, nil
}

// idxERC721Transfer is an ERC-721 transfer.
type idxERC721Transfer struct {
	Token           string `json:"token"`
	From            string `json:"from"`
	To              string `json:"to"`
	TokenID         string `json:"tokenId"`
	TransactionHash string `json:"transactionHash"`
	BlockNumber     string `json:"blockNumber"`
	LogIndex        string `json:"logIndex"`
	Timestamp       string `json:"timestamp"`
}

func erc721Of(t *port.ERC721Transfer) (idxERC721Transfer, error) {
	if t == nil || t.TokenId == nil {
		return idxERC721Transfer{}, errors.New("an ERC-721 transfer has no token id")
	}
	return idxERC721Transfer{
		Token: LowerAddress(t.ContractAddress), From: LowerAddress(t.From), To: LowerAddress(t.To),
		TokenID: SignedQuantity(t.TokenId), TransactionHash: t.TransactionHash.Hex(),
		BlockNumber: Quantity(t.BlockNumber), LogIndex: Quantity(uint64(t.LogIndex)), Timestamp: Quantity(t.Timestamp),
	}, nil
}

// idxTransferReq is the params of a method that gets one transfer.
type idxTransferReq struct {
	TxHash   json.RawMessage `json:"txHash"`
	LogIndex json.RawMessage `json:"logIndex"`
}

// getTransfer answers the transfer read returns, or null when there is none.
func getTransfer[T, R any](ctx context.Context, h *Handler, message string, params json.RawMessage,
	read func(port.AddressIndexReader, context.Context, common.Hash, uint) (T, error),
	encode func(T) (R, error)) (interface{}, *Error) {
	var req idxTransferReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	tx, rpcErr := ReadHash(req.TxHash, idxTxHash)
	if rpcErr != nil {
		return nil, rpcErr
	}
	logIndex, rpcErr := ReadQuantity(req.LogIndex, idxLogIndex)
	if rpcErr != nil {
		return nil, rpcErr
	}
	index, rpcErr := h.featureReader(ctx, transfersFeature)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// No block holds that many logs, and the stores number them in 32 bits.
	if logIndex > maxStoredIndex {
		return nullResult(), nil
	}
	transfer, err := read(index, ctx, tx, uint(logIndex))
	if errors.Is(err, port.ErrNotFound) {
		return nullResult(), nil
	}
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, message, err)
	}
	out, err := encode(transfer)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, message, err)
	}
	return out, nil
}

func (h *Handler) idxGetERC20Transfer(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return getTransfer(ctx, h, "failed to get the ERC-20 transfer", params,
		port.AddressIndexReader.GetERC20Transfer, erc20Of)
}

func (h *Handler) idxGetERC721Transfer(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return getTransfer(ctx, h, "failed to get the ERC-721 transfer", params,
		port.AddressIndexReader.GetERC721Transfer, erc721Of)
}

// idxListTransfersReq is the params of a transfer list.
type idxListTransfersReq struct {
	Token json.RawMessage `json:"token"`
	From  json.RawMessage `json:"from"`
	To    json.RawMessage `json:"to"`
	After json.RawMessage `json:"after"`
	Limit json.RawMessage `json:"limit"`
}

// listTransfers answers one page of the transfers of the selected address.
func listTransfers[T any, R listedTransfer](ctx context.Context, h *Handler, method, message string, params json.RawMessage,
	byToken func(port.AddressIndexReader, context.Context, common.Address, port.Page) ([]T, string, error),
	byAddress func(port.AddressIndexReader, context.Context, common.Address, bool, port.Page) ([]T, string, error),
	encode func(T) (R, error)) (interface{}, *Error) {
	var req idxListTransfersReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	values := []json.RawMessage{req.Token, req.From, req.To}
	selected, rpcErr := ReadSelector(transferSelectors, values...)
	if rpcErr != nil {
		return nil, rpcErr
	}
	addr, rpcErr := ReadAddress(values[selected], transferSelectors[selected])
	if rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	list := listKey(method, transferSelectors[selected], addr)
	if rpcErr := openCursor(&page, list); rpcErr != nil {
		return nil, rpcErr
	}
	index, rpcErr := h.featureReader(ctx, transfersFeature)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// A store without snapshots can roll a block back between the reads of the
	// index and of a transfer, or include its transaction again with other
	// logs: read the page again.
	selector, want := transferSelectors[selected], LowerAddress(addr)
	var cause error
pages:
	for range readAttempts {
		var (
			transfers []T
			next      string
			err       error
		)
		if transferSelectors[selected] == idxToken {
			transfers, next, err = byToken(index, ctx, addr, page)
		} else {
			transfers, next, err = byAddress(index, ctx, addr, transferSelectors[selected] == idxFrom, page)
		}
		if errors.Is(err, port.ErrInvalidCursor) {
			return nil, InvalidCursorError()
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, message, err)
		}
		if !wholePage(len(transfers), next, page) {
			cause = errShortPage
			continue
		}
		items := make([]R, len(transfers))
		for i, t := range transfers {
			if items[i], err = encode(t); err != nil {
				return nil, InternalFailure(ctx, h.logger, message, err)
			}
			if items[i].party(selector) != want {
				cause = errBlockMoved
				continue pages
			}
		}
		return listResult("transfers", items, bindCursor(list, next)), nil
	}
	return nil, InternalFailure(ctx, h.logger, message, cause)
}

func (h *Handler) idxListERC20Transfers(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return listTransfers(ctx, h, methodIdxListERC20Transfers, "failed to list ERC-20 transfers", params,
		port.AddressIndexReader.GetERC20TransfersByToken, port.AddressIndexReader.GetERC20TransfersByAddress, erc20Of)
}

func (h *Handler) idxListERC721Transfers(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return listTransfers(ctx, h, methodIdxListERC721Transfers, "failed to list ERC-721 transfers", params,
		port.AddressIndexReader.GetERC721TransfersByToken, port.AddressIndexReader.GetERC721TransfersByAddress, erc721Of)
}

// uint256Pattern is a quantity of at most 256 bits.
var uint256Pattern = regexp.MustCompile(`^0x(0|[1-9a-f][0-9a-f]{0,63})$`)

// readUint256 reads a required hex quantity of at most 256 bits.
func readUint256(raw json.RawMessage, name string) (*big.Int, *Error) {
	return requiredValue(raw, name, func(raw json.RawMessage, name string) (*big.Int, *Error) {
		s, rpcErr := readString(raw, name)
		if rpcErr != nil {
			return nil, rpcErr
		}
		if !uint256Pattern.MatchString(s) {
			return nil, invalidParams(name + " is not a hex quantity of at most 256 bits")
		}
		n, _ := new(big.Int).SetString(strings.TrimPrefix(s, "0x"), 16)
		return n, nil
	})
}

// idxGetERC721OwnerReq is the params of idx_getERC721Owner.
type idxGetERC721OwnerReq struct {
	Token   json.RawMessage `json:"token"`
	TokenID json.RawMessage `json:"tokenId"`
}

func (h *Handler) idxGetERC721Owner(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req idxGetERC721OwnerReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	token, rpcErr := ReadAddress(req.Token, idxToken)
	if rpcErr != nil {
		return nil, rpcErr
	}
	id, rpcErr := readUint256(req.TokenID, idxTokenID)
	if rpcErr != nil {
		return nil, rpcErr
	}
	index, rpcErr := h.featureReader(ctx, transfersFeature)
	if rpcErr != nil {
		return nil, rpcErr
	}
	owner, err := index.GetERC721Owner(ctx, token, id)
	if errors.Is(err, port.ErrNotFound) {
		return nullResult(), nil
	}
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to get the ERC-721 owner", err)
	}
	return LowerAddress(owner), nil
}

// maxStoredIndex bounds an index within a block or a transaction: the stores
// keep them in 32 bits.
const maxStoredIndex = 1<<31 - 1

// encodeKeyCursor returns the cursor of a list the API pages by a key of its
// own: the items after key in the list named scope.
func encodeKeyCursor(scope string, key uint64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(scope + "|" + strconv.FormatUint(key, 10)))
}

// decodeKeyCursor returns the key of a cursor of the list named scope. It is
// below maxStoredIndex, so the position after it is an int everywhere.
func decodeKeyCursor(scope, cursor string) (uint64, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, false
	}
	rest, ok := strings.CutPrefix(string(raw), scope+"|")
	if !ok {
		return 0, false
	}
	key, err := strconv.ParseUint(rest, 10, 31)
	return key, err == nil && key < maxStoredIndex
}

// addAssetShapes adds the shapes the transfer and set code methods share.
func addAssetShapes(shapes map[string]ResultSchema) {
	transfer := func(amount string, member shapeMember) ResultSchema {
		return objectResult(
			told(always("token", addressResult), "the "+amount+" contract"),
			always("from", addressResult),
			always("to", addressResult),
			member,
			always("transactionHash", hashResult),
			always("blockNumber", quantityResult),
			told(always("logIndex", quantityResult), "the index of the Transfer log in its block"),
			told(always("timestamp", quantityResult), "the time of the block in seconds"),
		)
	}
	shapes[shapeERC20Transfer] = transfer("ERC-20",
		told(always("value", quantityResult), "the amount in the token's smallest unit"))
	shapes[shapeERC721Transfer] = transfer("ERC-721", always("tokenId", quantityResult))
	shapes[shapeSetCodeAuthorization] = setCodeAuthorizationShape()
}

// idxTransferSpecs describes the methods of this file.
func idxTransferSpecs() []Spec {
	v2 := []Protocol{ProtocolV2}
	incomplete := []ErrorDescriptor{{Code: IndexIncomplete, Message: indexIncompleteMessage}}
	address := func(name, text string) ParamDescriptor {
		return patterned(described(required(name, ParamAddress), text), patternAddress)
	}
	get := []ParamDescriptor{
		patterned(described(required(idxTxHash, ParamHash), "the hash of the transaction"), patternHash32),
		quantityParam(idxLogIndex, true, "the index of the Transfer log in its block, a hex quantity"),
	}
	selector := func(name, text string) ParamDescriptor {
		p := patterned(described(optional(name, ParamAddress),
			text+"; give exactly one of token, from and to"), patternAddress)
		p.Nullable = true
		return p
	}
	list := append([]ParamDescriptor{
		selector(idxToken, "the token contract"),
		selector(idxFrom, "the sender"),
		selector(idxTo, "the recipient"),
	}, pageParamsV2("transfers")...)
	tokenID := patterned(described(required(idxTokenID, ParamString), "the token id, a hex quantity of at most 256 bits"), patternQuantity)
	erc20 := nullableResult(refResult(shapeERC20Transfer))
	erc721 := nullableResult(refResult(shapeERC721Transfer))
	erc20s := listSchema("transfers", refResult(shapeERC20Transfer))
	erc721s := listSchema("transfers", refResult(shapeERC721Transfer))
	owner := nullableResult(addressResult)
	return []Spec{
		{Name: methodIdxGetERC20Transfer,
			Summary: "Returns the ERC-20 transfer a log records, or null when the log is none.",
			Params:  get, Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetERC20Transfer, Result: &erc20},
		{Name: methodIdxListERC20Transfers,
			Summary: "Returns one page of the ERC-20 transfers of a token contract, a sender or a recipient, " +
				"in block and log order, oldest first. A chain's native coin contract has none. Give " + oneOf(transferSelectors) + ".",
			Params: list, Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListERC20Transfers, Result: &erc20s},
		{Name: methodIdxGetERC721Transfer,
			Summary: "Returns the ERC-721 transfer a log records, or null when the log is none.",
			Params:  get, Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetERC721Transfer, Result: &erc721},
		{Name: methodIdxListERC721Transfers,
			Summary: "Returns one page of the ERC-721 transfers of a token contract, a sender or a recipient, " +
				"in block and log order, oldest first. Give " + oneOf(transferSelectors) + ".",
			Params: list, Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxListERC721Transfers, Result: &erc721s},
		{Name: methodIdxGetERC721Owner,
			Summary: "Returns the owner of an ERC-721 token as of the latest indexed block, from the indexed Transfer logs, " +
				"not from the contract. A burned token answers the zero address, a token with no indexed transfer null.",
			Params: []ParamDescriptor{address(idxToken, "the token contract"), tokenID},
			Errors: incomplete, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetERC721Owner, Result: &owner},
	}
}
