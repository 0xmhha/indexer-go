package graphql

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/ast"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// The payload format "graphql": a connection that names it in connection_init
// has its documents validated against the schema, and each "next" message is
// an execution of the document over the event, as a query of the same data
// would answer it.
//
// The engine makes one sharedEvent per event and kind while publishing. The
// writers of the connections have it executed outside the engine
// (subscription_render.go); connections that sent the same document,
// operation name and variables share one execution and its bytes.

const (
	payloadFormatField   = "payloadFormat"
	payloadFormatGraphQL = "graphql"

	// graphqlTopic prefixes the engine topics of the format.
	graphqlTopic = "graphql:"

	// defaultRenderWait bounds one read or execution when no execution time
	// limit is configured.
	defaultRenderWait = 10 * time.Second

	// maxFormatSubscriptions bounds the subscriptions of one connection with
	// payloadFormat "graphql": each distinct document is executed for every
	// event.
	maxFormatSubscriptions = 32

	argFilter       = "filter"
	argFromSequence = "fromSequence"
)

var errPayloadFormatUnavailable = errors.New("payloadFormat is not supported by this server")

// parsePayloadFormat reports whether a connection_init payload asks for the
// format "graphql". Any other value of the field is an error.
func parsePayloadFormat(payload json.RawMessage) (bool, error) {
	var members map[string]json.RawMessage
	if json.Unmarshal(payload, &members) != nil {
		return false, nil
	}
	raw, ok := members[payloadFormatField]
	if !ok {
		return false, nil
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value != payloadFormatGraphQL {
		return false, fmt.Errorf("%s must be %q", payloadFormatField, payloadFormatGraphQL)
	}
	return true, nil
}

// subscriptionRequest is a subscribe message as far as its document decides
// it: the kind, and the variables the filter and the delivery options are
// read from.
type subscriptionRequest struct {
	kind      string
	variables map[string]interface{}
	plan      *subscriptionPlan // nil for a connection without payloadFormat
}

// readSubscription reads the document of a subscribe message; false after it
// answered the id with an error.
func (c *subscriptionClient) readSubscription(id string, sub subscribePayload) (subscriptionRequest, bool) {
	if c.graphqlPayload {
		request, errs := c.server.handler.compileSubscription(sub)
		if len(errs) > 0 {
			c.logger.Info("refusing a subscription document", zap.String("conn", c.connID), zap.String("id", id),
				zap.Int("errors", len(errs)))
			payload, _ := json.Marshal(errs)
			c.sendMessage(wsMessage{ID: id, Type: "error", Payload: payload})
			return request, false
		}
		return request, true
	}
	read, err := readPlainSubscription(sub.Query, sub.OperationName)
	if err != nil || read.kind == "" {
		c.sendError(id, "invalid subscription query")
		return subscriptionRequest{}, false
	}
	if read.unreadable && !c.warnedUnreadable {
		c.warnedUnreadable = true
		c.logger.Warn("serving a subscription document that cannot be parsed",
			zap.String("conn", c.connID), zap.String("type", read.kind))
	}
	if read.notSubscription && !c.warnedOperation {
		c.warnedOperation = true
		c.logger.Warn("serving a document that is not a subscription operation",
			zap.String("conn", c.connID), zap.String("type", read.kind))
	}
	if read.severalRootFields && !c.warnedRootFields {
		c.warnedRootFields = true
		c.logger.Warn("serving one of the root fields of a subscription document",
			zap.String("conn", c.connID), zap.String("type", read.kind))
	}
	return subscriptionRequest{kind: read.kind, variables: sub.Variables}, true
}

// subscriptionPlan is a validated subscription document of one client
// subscription.
type subscriptionPlan struct {
	handler       *Handler
	doc           *document
	kind          string
	operationName string
	variables     map[string]interface{} // the declared ones
	// identity is equal for subscriptions whose executions are.
	identity [sha256.Size]byte
}

func subscriptionError(format string, args ...interface{}) []gqlerrors.FormattedError {
	return gqlerrors.FormatErrors(fmt.Errorf(format, args...))
}

// compileSubscription validates a subscribe message against the schema: a
// subscription operation with exactly one root field, within the request
// limits. The request's variables are the client's, with the field's
// arguments over those of the same name.
func (h *Handler) compileSubscription(sub subscribePayload) (request subscriptionRequest, errs []gqlerrors.FormattedError) {
	// This runs on a connection's goroutine, where nothing else recovers: the
	// library panics on some documents it parses.
	defer func() {
		if v := recover(); v != nil {
			h.logger.Warn("failed to validate a subscription document", zap.Any("panic", v))
			request, errs = subscriptionRequest{}, subscriptionError("the document could not be validated")
		}
	}()
	none := subscriptionRequest{}
	parsed, err := parseDocument(sub.Query)
	if err != nil {
		return none, gqlerrors.FormatErrors(err)
	}
	if h.limits.enabled() {
		if limit := h.checkDocumentLimits(parsed.ast, sub.Variables); limit != nil {
			return none, []gqlerrors.FormattedError{{Message: limit.Message, Extensions: limit.Extensions}}
		}
	}
	schema := h.schema.schema
	if validated := validateExecutionDocument(&schema, parsed.ast); !validated.IsValid {
		return none, parsed.locate(&graphql.Result{Errors: validated.Errors}).Errors
	}
	operations, fragments := definitionsOf(parsed.ast)
	op := operationNamed(operations, sub.OperationName)
	if op == nil && sub.OperationName == "" && len(operations) == 1 {
		op = operations[0]
	}
	if op == nil {
		return none, subscriptionError("operationName must name one of the document's operations")
	}
	if op.Operation != ast.OperationTypeSubscription {
		return none, subscriptionError("the operation must be a subscription")
	}
	walker := rootWalker{fragments: fragments, spread: map[string]bool{}}
	walker.walk(op.SelectionSet)
	keys, kind := map[string]bool{}, ""
	for _, f := range walker.fields {
		key := f.Name.Value
		if f.Alias != nil {
			key = f.Alias.Value
		}
		keys[key], kind = true, f.Name.Value
	}
	if len(keys) != 1 || strings.HasPrefix(kind, "__") {
		return none, subscriptionError("a subscription must select exactly one root field")
	}
	if _, builtin := builtinSubscriptions[kind]; !builtin {
		if _, ok := registeredSubscription(kind); !ok {
			return none, subscriptionError("the server does not deliver subscription %q", kind)
		}
	}

	plan := &subscriptionPlan{handler: h, doc: parsed, kind: kind, operationName: sub.OperationName,
		variables: map[string]interface{}{}}
	for _, d := range op.VariableDefinitions {
		name := d.Variable.Name.Value
		if v, ok := sub.Variables[name]; ok {
			plan.variables[name] = v
		}
	}
	identity, err := json.Marshal([]interface{}{sub.Query, sub.OperationName, plan.variables})
	if err != nil {
		return none, subscriptionError("invalid variables")
	}
	plan.identity = sha256.Sum256(identity)

	args, errs := plan.arguments()
	if len(errs) > 0 {
		return none, errs
	}
	variables := maps.Clone(sub.Variables)
	if variables == nil {
		variables = map[string]interface{}{}
	}
	if filter, ok := args[argFilter].(map[string]interface{}); ok && kind == "logs" {
		args[argFilter] = logFilterVariables(filter)
	}
	maps.Copy(variables, args)
	return subscriptionRequest{kind: kind, variables: variables, plan: plan}, nil
}

// logFilterVariables renames the members of the schema's LogFilter to those
// the logs subscription reads.
func logFilterVariables(filter map[string]interface{}) map[string]interface{} {
	out := maps.Clone(filter)
	for from, to := range map[string]string{"blockNumberFrom": "fromBlock", "blockNumberTo": "toBlock"} {
		if v, ok := out[from]; ok {
			delete(out, from)
			out[to] = v
		}
	}
	return out
}

// argumentProbe is the root value of the execution that reads the arguments
// of the root field.
type argumentProbe struct{ args map[string]interface{} }

// subscriptionResolver is the resolver of every subscription field: the
// event's value is in the root, under the field's name (resolve, or the
// default resolver, reads it).
func subscriptionResolver(resolve graphql.FieldResolveFn) graphql.FieldResolveFn {
	if resolve == nil {
		resolve = graphql.DefaultResolveFn
	}
	return func(p graphql.ResolveParams) (interface{}, error) {
		if probe, ok := p.Info.RootValue.(*argumentProbe); ok {
			probe.args = p.Args
			return nil, nil
		}
		return resolve(p)
	}
}

// arguments returns the root field's arguments as the executor reads them,
// from literals and variables.
func (p *subscriptionPlan) arguments() (map[string]interface{}, []gqlerrors.FormattedError) {
	probe := &argumentProbe{}
	result := p.execute(context.Background(), probe)
	if probe.args == nil && len(result.Errors) > 0 {
		// The variables do not fit: nothing was resolved.
		return nil, p.doc.locate(result).Errors
	}
	return probe.args, nil
}

func (p *subscriptionPlan) execute(ctx context.Context, root interface{}) *graphql.Result {
	return graphql.Execute(graphql.ExecuteParams{Schema: p.handler.schema.schema, Root: root, AST: p.doc.ast,
		OperationName: p.operationName, Args: p.variables, Context: ctx})
}

// subscriptionSource is the value of the subscription field for an event, in
// the form the query resolvers return. A block and a transaction are read
// from the store, so that every field answers as a query of them does; the
// event carries only a part (the outbox keeps no transaction). When the store
// no longer has it as the event saw it, the value holds what the event
// carries, and a field it does not carry answers an error. A read that fails
// is returned: the store may well have the object.
func (s *Schema) subscriptionSource(ctx context.Context, shared *sharedEvent) (interface{}, error) {
	switch ev := shared.event.(type) {
	case *events.BlockEvent:
		if shared.kind != "newBlock" {
			break
		}
		block, err := s.storage.GetBlockByHash(ctx, ev.Hash)
		switch {
		case err == nil && block != nil:
			return s.blockToMap(block), nil
		case err != nil && !errors.Is(err, port.ErrNotFound):
			return nil, err
		}
		return blockEventSource(ev), nil
	case *events.TransactionEvent:
		if shared.kind != "newTransaction" && shared.kind != "newPendingTransactions" {
			break
		}
		if ev.BlockHash != (common.Hash{}) {
			source, err := s.storedTransaction(ctx, ev)
			if source != nil || err != nil {
				return source, err
			}
		}
		return s.transactionEventSource(ev), nil
	case *events.LogEvent:
		if shared.kind == "logs" {
			return s.logToMap(ev.Log), nil
		}
	}
	// The other kinds' values are already in the query form.
	return shared.value, nil
}

// storedTransaction returns the event's transaction as the transaction query
// answers it, nil when the store does not hold it in the event's block.
func (s *Schema) storedTransaction(ctx context.Context, ev *events.TransactionEvent) (interface{}, error) {
	tx, location, err := s.storage.GetTransaction(ctx, ev.Hash)
	if errors.Is(err, port.ErrNotFound) {
		return nil, nil
	}
	if err != nil || location == nil || location.BlockHash != ev.BlockHash {
		return nil, err
	}
	out := s.transactionToMap(tx, location)
	block, err := s.storage.GetBlock(ctx, location.BlockHeight)
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return nil, err
	}
	if block != nil {
		out["blockTimestamp"] = fmt.Sprintf("%d", block.Time)
	}
	return out, nil
}

// notCarried is the value of a field the event does not carry: the resolver
// panics, which the executor turns into the field's error.
func notCarried(field string) func() interface{} {
	return func() interface{} {
		panic(publicerror.Input(fmt.Errorf("the event does not carry %s; query it", field)))
	}
}

// markNotCarried makes every field of the type that source has no value for
// answer notCarried, except those with a resolver, which find their own.
// Taking the names from the schema covers the fields only some chains have.
func (s *Schema) markNotCarried(typeName string, source map[string]interface{}) {
	object, ok := s.schema.Type(typeName).(*graphql.Object)
	if !ok {
		return
	}
	for name, field := range object.Fields() {
		if _, carried := source[name]; !carried && field.Resolve == nil {
			source[name] = notCarried(name)
		}
	}
}

// blockEventSource is what a block event carries: the header. Absent fields
// that may not be null (size) answer an error from the executor.
func blockEventSource(ev *events.BlockEvent) map[string]interface{} {
	out := map[string]interface{}{
		"number":           fmt.Sprintf("%d", ev.Number),
		"hash":             ev.Hash.Hex(),
		"transactionCount": ev.TxCount,
		"transactions":     notCarried("transactions"),
		"uncles":           notCarried("uncles"),
		"totalDifficulty":  nil, // not tracked
	}
	if ev.Block == nil {
		for _, field := range []string{"baseFeePerGas", "withdrawalsRoot", "blobGasUsed", "excessBlobGas"} {
			out[field] = notCarried(field)
		}
		return out
	}
	header := ev.Block.Header()
	out["parentHash"] = header.ParentHash.Hex()
	out["timestamp"] = fmt.Sprintf("%d", header.Time)
	out["miner"] = header.Coinbase.Hex()
	out["nonce"] = fmt.Sprintf("0x%x", header.Nonce.Uint64())
	out["gasLimit"] = fmt.Sprintf("%d", header.GasLimit)
	out["gasUsed"] = fmt.Sprintf("%d", header.GasUsed)
	out["extraData"] = fmt.Sprintf("0x%x", header.Extra)
	if header.Difficulty != nil {
		out["difficulty"] = header.Difficulty.String()
	}
	if header.BaseFee != nil {
		out["baseFeePerGas"] = header.BaseFee.String()
	}
	if header.WithdrawalsHash != nil {
		out["withdrawalsRoot"] = header.WithdrawalsHash.Hex()
	}
	if header.BlobGasUsed != nil {
		out["blobGasUsed"] = fmt.Sprintf("%d", *header.BlobGasUsed)
	}
	if header.ExcessBlobGas != nil {
		out["excessBlobGas"] = fmt.Sprintf("%d", *header.ExcessBlobGas)
	}
	return out
}

// transactionEventSource is what a transaction event carries, with the
// transaction of a pending one.
func (s *Schema) transactionEventSource(ev *events.TransactionEvent) map[string]interface{} {
	out := map[string]interface{}{
		"hash":           ev.Hash.Hex(),
		"from":           ev.From.Hex(),
		"to":             nil,
		"value":          ev.Value,
		txKeyReceipt:     nil,
		"blockTimestamp": nil,
	}
	if ev.To != nil {
		out["to"] = ev.To.Hex()
		out[txKeyContractAddress] = nil
	}
	if ev.BlockHash != (common.Hash{}) {
		out["blockNumber"] = fmt.Sprintf("%d", ev.BlockNumber)
		out[txKeyBlockHash] = ev.BlockHash.Hex()
		out["transactionIndex"] = int(ev.Index)
		out["blockTimestamp"] = notCarried("blockTimestamp")
	}
	tx := ev.Tx // only a pending transaction's event has it
	if tx == nil {
		s.markNotCarried("Transaction", out)
		return out
	}
	out["nonce"] = fmt.Sprintf("%d", tx.Nonce())
	out["gas"] = fmt.Sprintf("%d", tx.Gas())
	out["type"] = int(tx.Type())
	out["input"] = fmt.Sprintf("0x%x", tx.Data())
	out["gasPrice"] = tx.GasPrice().String()
	out["maxFeePerGas"] = tx.GasFeeCap().String()
	out["maxPriorityFeePerGas"] = tx.GasTipCap().String()
	out["chainId"] = tx.ChainId().String()
	v, r, sig := tx.RawSignatureValues()
	out["v"], out["r"], out["s"] = bigString(v), fmt.Sprintf("0x%x", bigBytes(r)), fmt.Sprintf("0x%x", bigBytes(sig))
	out["accessList"] = notCarried("accessList")
	out["authorizationList"] = notCarried("authorizationList")
	return out
}
