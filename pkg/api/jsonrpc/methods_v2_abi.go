package jsonrpc

// The idx_* methods about contract ABIs. They read the stored ABI, so what
// they answer does not depend on the ABIs the process loaded at startup.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/zap"

	abidata "github.com/0xmhha/indexer-go/internal/abi"
	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The names of the methods of this file.
const (
	methodIdxSetContractABI    = "idx_setContractABI"
	methodIdxGetContractABI    = "idx_getContractABI"
	methodIdxDeleteContractABI = "idx_deleteContractABI"
	methodIdxDecodeLog         = "idx_decodeLog"
)

// The names of their params.
const (
	idxABI    = "abi"
	idxTopics = "topics"
	idxData   = "data"
)

// maxLogTopics is the most topics a log holds.
const maxLogTopics = 4

// idxSetABIReq is the params of idx_setContractABI.
type idxSetABIReq struct {
	Address json.RawMessage `json:"address"`
	ABI     json.RawMessage `json:"abi"`
}

// readContractABIParams reads the params of idx_setContractABI: the limits and
// the checks of internal/abi, and a JSON array, which is what get answers.
func readContractABIParams(params json.RawMessage) (common.Address, string, *Error) {
	var (
		req  idxSetABIReq
		addr common.Address
	)
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return addr, "", rpcErr
	}
	addr, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return addr, "", rpcErr
	}
	if addr == (common.Address{}) {
		return addr, "", invalidParams("address must not be the zero address")
	}
	text, rpcErr := requiredValue(req.ABI, idxABI, readString)
	if rpcErr != nil {
		return addr, "", rpcErr
	}
	if err := abidata.ValidateABI(text); err != nil {
		return addr, "", NewError(InvalidParams, "invalid ABI", err.Error())
	}
	if !strings.HasPrefix(strings.TrimSpace(text), "[") || !json.Valid([]byte(text)) {
		return addr, "", invalidParams("abi must be one JSON array")
	}
	return addr, text, nil
}

func (h *Handler) idxSetContractABI(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	addr, text, rpcErr := readContractABIParams(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	defer h.abiDecoder.LockChanges()()
	// A failed write leaves the decoder as it was.
	if err := h.storage.SetABI(ctx, addr, []byte(text)); err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to store ABI", err, zap.Stringer("address", addr))
	}
	// Version 1 decodes logs with the loaded ABIs.
	if err := h.abiDecoder.LoadABI(addr, "", text); err != nil {
		h.logger.Warn("failed to load ABI into decoder", zap.Stringer("address", addr), zap.Error(err))
	}
	return true, nil
}

// idxAddressParam reads the params of a method that takes one address.
func idxAddressParam(params json.RawMessage) (common.Address, *Error) {
	var req idxAddressReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return common.Address{}, rpcErr
	}
	return ReadAddress(req.Address, idxAddress)
}

func (h *Handler) idxDeleteContractABI(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	addr, rpcErr := idxAddressParam(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	defer h.abiDecoder.LockChanges()()
	// A failed delete leaves the decoder as it was.
	if err := h.storage.DeleteABI(ctx, addr); err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to delete ABI", err, zap.Stringer("address", addr))
	}
	h.abiDecoder.UnloadABI(addr)
	return true, nil
}

// storedABI reads and parses the stored ABI of a contract; text is nil when
// it has none. Version 1 also stores text with more after the ABI, and null:
// text is the first JSON value, as abidata.Parse reads it, and null is an
// empty array.
func (h *Handler) storedABI(ctx context.Context, addr common.Address) (abi.ABI, []byte, *Error) {
	const message = "failed to get ABI"
	text, err := h.storage.GetABI(ctx, addr)
	if errors.Is(err, port.ErrNotFound) {
		return abi.ABI{}, nil, nil
	}
	if err != nil {
		return abi.ABI{}, nil, InternalFailure(ctx, h.logger, message, err, zap.Stringer("address", addr))
	}
	parsed, err := abidata.Parse(string(text))
	var first json.RawMessage
	if err == nil {
		err = json.NewDecoder(bytes.NewReader(text)).Decode(&first)
	}
	if err != nil {
		// What is stored is the server's, not the caller's.
		return abi.ABI{}, nil, InternalFailure(ctx, h.logger, message, &port.StoreError{Cause: err},
			zap.Stringer("address", addr))
	}
	if string(first) == "null" {
		first = json.RawMessage("[]")
	}
	return parsed, first, nil
}

// idxABIEvent is an event of an ABI.
type idxABIEvent struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
	Topic     string `json:"topic,omitempty"` // an anonymous event has none
}

// idxABIFunction is a function of an ABI.
type idxABIFunction struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
	Selector  string `json:"selector"`
}

// idxContractABI is the result of idx_getContractABI.
type idxContractABI struct {
	Address   string           `json:"address"`
	ABI       json.RawMessage  `json:"abi"`
	Events    []idxABIEvent    `json:"events"`
	Functions []idxABIFunction `json:"functions"`
}

func (h *Handler) idxGetContractABI(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	addr, rpcErr := idxAddressParam(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	parsed, text, rpcErr := h.storedABI(ctx, addr)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if text == nil {
		return nullResult(), nil
	}
	out := idxContractABI{Address: LowerAddress(addr), ABI: text,
		Events: []idxABIEvent{}, Functions: []idxABIFunction{}}
	for _, e := range parsed.Events {
		event := idxABIEvent{Name: e.RawName, Signature: e.Sig}
		if !e.Anonymous {
			event.Topic = e.ID.Hex()
		}
		out.Events = append(out.Events, event)
	}
	slices.SortStableFunc(out.Events, func(a, b idxABIEvent) int {
		return strings.Compare(a.Signature+a.Topic, b.Signature+b.Topic)
	})
	for _, m := range parsed.Methods {
		out.Functions = append(out.Functions, idxABIFunction{Name: m.RawName, Signature: m.Sig, Selector: hexutil.Encode(m.ID)})
	}
	slices.SortStableFunc(out.Functions, func(a, b idxABIFunction) int { return strings.Compare(a.Signature, b.Signature) })
	return out, nil
}

// idxDecodeLogReq is the params of idx_decodeLog.
type idxDecodeLogReq struct {
	Address json.RawMessage `json:"address"`
	Topics  json.RawMessage `json:"topics"`
	Data    json.RawMessage `json:"data"`
}

// logToDecode is the log idx_decodeLog is asked about.
type logToDecode struct {
	address common.Address
	topics  []common.Hash
	data    []byte
}

// readLogParams reads the params of idx_decodeLog. Data left out is empty.
func readLogParams(params json.RawMessage) (logToDecode, *Error) {
	var (
		req idxDecodeLogReq
		log logToDecode
	)
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return log, rpcErr
	}
	address, rpcErr := ReadAddress(req.Address, idxAddress)
	if rpcErr != nil {
		return log, rpcErr
	}
	log.address = address
	if Given(req.Topics) == nil {
		return log, invalidParams("missing topics")
	}
	var topics []json.RawMessage
	if err := json.Unmarshal(req.Topics, &topics); err != nil || len(topics) > maxLogTopics {
		return log, invalidParams(fmt.Sprintf("topics must be an array of at most %d hashes", maxLogTopics))
	}
	log.topics = make([]common.Hash, len(topics))
	for i, raw := range topics {
		if log.topics[i], rpcErr = ReadHash(raw, idxTopics); rpcErr != nil {
			return log, rpcErr
		}
	}
	if Given(req.Data) != nil {
		text, rpcErr := readString(req.Data, idxData)
		if rpcErr != nil {
			return log, rpcErr
		}
		data, err := hexutil.Decode(text)
		if err != nil {
			return log, invalidParams("data must be bytes in hex with 0x")
		}
		log.data = data
	}
	return log, nil
}

// idxDecodedArg is one argument of a decoded event.
type idxDecodedArg struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Indexed bool   `json:"indexed"`
	// Hashed says the value is the topic: an indexed argument of a dynamic or
	// composite type, of which the log holds only a hash.
	Hashed bool `json:"hashed"`
	Value  any  `json:"value"`
}

// idxDecodedLog is the result of idx_decodeLog.
type idxDecodedLog struct {
	Name      string          `json:"name"`
	Signature string          `json:"signature"`
	Args      []idxDecodedArg `json:"args"`
}

func (h *Handler) idxDecodeLog(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	log, rpcErr := readLogParams(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	parsed, text, rpcErr := h.storedABI(ctx, log.address)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// No ABI, no topic to name the event, or an event the ABI does not have:
	// nothing is found.
	if text == nil || len(log.topics) == 0 {
		return nullResult(), nil
	}
	event, ok := eventOf(parsed, log.topics)
	if !ok {
		return nullResult(), nil
	}
	args, rpcErr := decodeArgs(event, log)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return idxDecodedLog{Name: event.RawName, Signature: event.Sig, Args: args}, nil
}

// indexedCount is how many topics after the first the event takes.
func indexedCount(e abi.Event) int {
	n := 0
	for _, input := range e.Inputs {
		if input.Indexed {
			n++
		}
	}
	return n
}

// eventOf returns the event the first topic names. Of events with one
// signature, the one whose indexed arguments the topics fit is taken. An
// anonymous event has no topic that names it.
func eventOf(parsed abi.ABI, topics []common.Hash) (abi.Event, bool) {
	var (
		found abi.Event
		ok    bool
	)
	for _, name := range slices.Sorted(maps.Keys(parsed.Events)) {
		e := parsed.Events[name]
		if e.Anonymous || e.ID != topics[0] {
			continue
		}
		if indexedCount(e) == len(topics)-1 {
			return e, true
		}
		if !ok {
			found, ok = e, true
		}
	}
	return found, ok
}

// hashedTopic reports whether a topic holds the hash of a value of the type,
// not the value.
func hashedTopic(t abi.Type) bool {
	switch t.T {
	case abi.StringTy, abi.BytesTy, abi.SliceTy, abi.ArrayTy, abi.TupleTy:
		return true
	}
	return false
}

// decodeArgs returns the arguments of the log in the order of the event.
func decodeArgs(event abi.Event, log logToDecode) ([]idxDecodedArg, *Error) {
	const (
		topicsMisfit = "the topics do not fit the event"
		dataMisfit   = "the data does not fit the event"
	)
	if indexedCount(event) != len(log.topics)-1 {
		return nil, invalidParams(topicsMisfit)
	}
	var plain abi.Arguments
	for _, input := range event.Inputs {
		if !input.Indexed {
			plain = append(plain, input)
		}
	}
	values, err := abidata.Unpack(plain, log.data)
	if err != nil || len(values) != len(plain) {
		return nil, invalidParams(dataMisfit)
	}
	topics := log.topics[1:]
	args := make([]idxDecodedArg, len(event.Inputs))
	for i, input := range event.Inputs {
		arg := idxDecodedArg{Name: input.Name, Type: input.Type.String(), Indexed: input.Indexed}
		misfit := dataMisfit
		var value any
		switch {
		case !input.Indexed:
			value, values = values[0], values[1:]
		case hashedTopic(input.Type):
			arg.Hashed, arg.Value, topics = true, topics[0].Hex(), topics[1:]
			args[i] = arg
			continue
		default:
			misfit = topicsMisfit
			one, err := abidata.Unpack(abi.Arguments{{Type: input.Type}}, topics[0].Bytes())
			if err != nil || len(one) != 1 {
				return nil, invalidParams(misfit)
			}
			value, topics = one[0], topics[1:]
		}
		if arg.Value, err = abiValue(input.Type, reflect.ValueOf(value)); err != nil {
			return nil, invalidParams(misfit)
		}
		args[i] = arg
	}
	return args, nil
}

// abiValue writes a decoded value in the JSON form of version 2: integers as
// quantities ("-0x..." below zero), addresses and bytes in lower case hex,
// booleans and strings as they are, arrays as arrays, and tuples as arrays of
// their components in order.
func abiValue(t abi.Type, v reflect.Value) (any, error) {
	wrong := errors.New("jsonrpc: a decoded value is not of its type")
	if !v.IsValid() {
		return nil, wrong
	}
	switch t.T {
	case abi.IntTy, abi.UintTy:
		if n, ok := v.Interface().(*big.Int); ok && n != nil {
			return SignedQuantity(n), nil
		}
		switch {
		case v.CanInt():
			return SignedQuantity(big.NewInt(v.Int())), nil
		case v.CanUint():
			return Quantity(v.Uint()), nil
		}
	case abi.BoolTy:
		if v.Kind() == reflect.Bool {
			return v.Bool(), nil
		}
	case abi.StringTy:
		if v.Kind() == reflect.String {
			return v.String(), nil
		}
	case abi.AddressTy:
		if a, ok := v.Interface().(common.Address); ok {
			return LowerAddress(a), nil
		}
	case abi.BytesTy, abi.FixedBytesTy, abi.FunctionTy, abi.HashTy:
		if (v.Kind() == reflect.Slice || v.Kind() == reflect.Array) && v.Type().Elem().Kind() == reflect.Uint8 {
			b := make([]byte, v.Len())
			reflect.Copy(reflect.ValueOf(b), v)
			return hexutil.Encode(b), nil
		}
	case abi.SliceTy, abi.ArrayTy:
		if v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
			out := make([]any, v.Len())
			for i := range out {
				var err error
				if out[i], err = abiValue(*t.Elem, v.Index(i)); err != nil {
					return nil, err
				}
			}
			return out, nil
		}
	case abi.TupleTy:
		if v.Kind() == reflect.Struct && v.NumField() == len(t.TupleElems) {
			out := make([]any, len(t.TupleElems))
			for i, elem := range t.TupleElems {
				var err error
				if out[i], err = abiValue(*elem, v.Field(i)); err != nil {
					return nil, err
				}
			}
			return out, nil
		}
	}
	return nil, wrong
}

// idxABISpecs describes the methods of this file.
func idxABISpecs() []Spec {
	v2 := []Protocol{ProtocolV2}
	address := patterned(described(required(idxAddress, ParamAddress), "the address of the contract"), patternAddress)
	contract := []ParamDescriptor{address}
	text := described(required(idxABI, ParamString), "the ABI, a JSON array as a string, at most 1 MiB")
	topics := each(described(required(idxTopics, ParamArray),
		"the topics of the log, at most 4; the first names the event"), patterned(ParamDescriptor{Type: ParamHash}, patternHash32))
	topics.MaxItems = maxLogTopics
	data := described(optional(idxData, ParamString), "the data of the log in hex with 0x; left out, empty")
	data.Nullable = true
	stringMember := stringResult("")
	stored := nullableResult(objectResult(
		always("address", addressResult),
		told(always("abi", arrayResult(anyMembers)), "the stored ABI"),
		told(always("events", arrayResult(objectResult(
			always("name", stringMember),
			always("signature", stringMember),
			told(sometimes("topic", hashResult), "the first topic of its logs; an anonymous event has none"),
		))), "in the order of their signatures"),
		told(always("functions", arrayResult(objectResult(
			always("name", stringMember),
			always("signature", stringMember),
			always("selector", stringResult(`^0x[0-9a-f]{8}$`)),
		))), "in the order of their signatures"),
	))
	value := ResultSchema{Description: "by type: an integer is a hex quantity (\"-0x...\" below zero), an address and " +
		"bytes are lower case hex, a bool is a boolean, a string is a string, an array is an array, and a tuple is an " +
		"array of its components in order; when hashed, the 32 byte topic"}
	decoded := nullableResult(objectResult(
		always("name", stringMember),
		always("signature", stringMember),
		told(always("args", arrayResult(objectResult(
			told(always("name", stringMember), "the name of the argument; an unnamed one is arg<position>, "+
				"counted from 0. Names can repeat"),
			always("type", stringMember),
			always("indexed", booleanResult),
			told(always("hashed", booleanResult), "the log holds only a hash of the value"),
			always("value", value),
		))), "in the order of the event"),
	))
	done := booleanResult
	return []Spec{
		{Name: methodIdxSetContractABI,
			Summary: "Stores the ABI of a contract, replacing the one it has. Returns true.",
			Params:  []ParamDescriptor{address, text}, ParamStructure: ParamsByName,
			Access: AccessMutate, Scope: middleware.ScopeAdminABI, Protocols: v2,
			builtin: (*Handler).idxSetContractABI, Result: &done},
		{Name: methodIdxGetContractABI,
			Summary: "Returns the stored ABI of a contract with its events and functions, or null when it has none.",
			Params:  contract, ParamStructure: ParamsByName, Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxGetContractABI, Result: &stored},
		{Name: methodIdxDeleteContractABI,
			Summary: "Deletes the stored ABI of a contract. Returns true, also when it had none.",
			Params:  contract, ParamStructure: ParamsByName,
			Access: AccessMutate, Scope: middleware.ScopeAdminABI, Protocols: v2,
			builtin: (*Handler).idxDeleteContractABI, Result: &done},
		{Name: methodIdxDecodeLog,
			Summary: "Decodes a log with the stored ABI of its contract. Returns null when the contract has no ABI, " +
				"the log has no topic or the ABI has no such event; topics or data that do not fit the event are invalid params.",
			Params: []ParamDescriptor{address, topics, data}, ParamStructure: ParamsByName,
			Access: AccessRead, Protocols: v2,
			builtin: (*Handler).idxDecodeLog, Result: &decoded},
	}
}
