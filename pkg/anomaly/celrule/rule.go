package celrule

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/checker"
	celast "github.com/google/cel-go/common/ast"
	celenv "github.com/google/cel-go/common/env"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/overloads"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/interpreter"

	"github.com/0xmhha/indexer-go/internal/lru"
)

const (
	maxExpressionLength = 2048
	// costLimit bounds an evaluation and its estimate, in cel.CostLimit
	// units, as for a notification's expressions.
	costLimit = 100_000
	// stringSize bounds the strings an expression reads, for the estimate. No
	// function of the environment makes a string longer than the expression.
	stringSize = 4096
	// maxIntegerLength is the longest string bigCmp reads. A sum of uint256
	// values over a window has fewer than 90 decimal digits.
	maxIntegerLength = 128
	// interruptFrequency is the number of iterations of a macro between two
	// looks at the context.
	interruptFrequency = 100
	// A window function costs windowCost and blockCost per block of its window.
	windowCost = 1000
	blockCost  = 20
	// MaxReads is the number of different windows one evaluation reads.
	MaxReads = 8
	// DefaultCacheSize is the number of compiled rules a Compiler keeps.
	DefaultCacheSize = 1024
)

const (
	fnWindowAvg       = "windowAvg"
	fnZScore          = "zScore"
	fnTxCountInWindow = "txCountInWindow"
	fnBigCmp          = "bigCmp"
)

// windowFunctions are the functions that read, each with one overload of a
// string and an int.
var windowFunctions = []struct {
	name, overload string
	result         *cel.Type
}{
	{fnWindowAvg, "windowAvg_string_int", cel.StringType},
	{fnZScore, "zScore_string_int", cel.IntType},
	{fnTxCountInWindow, "txCountInWindow_string_int", cel.IntType},
}

// ErrRule is wrapped by the reason a rule does not compile.
var ErrRule = errors.New("invalid anomaly rule")

// compileError says why a rule was refused. Its text is about the caller's
// own expression.
type compileError struct{ reason string }

func (e *compileError) Error() string { return ErrRule.Error() + ": " + e.reason }
func (e *compileError) Unwrap() error { return ErrRule }

// FixedText keeps the text for internal/publicerror.
func (e *compileError) FixedText() {}

func refuse(format string, args ...any) error { return &compileError{fmt.Sprintf(format, args...)} }

// Compiler compiles rules. It is safe for concurrent use.
type Compiler struct {
	env   *cel.Env
	cache *lru.Cache[string, *Rule]
}

// NewCompiler returns a compiler that keeps the cacheSize rules compiled
// last, such as DefaultCacheSize.
func NewCompiler(cacheSize int) (*Compiler, error) {
	cache, err := lru.New[string, *Rule](cacheSize)
	if err != nil {
		return nil, fmt.Errorf("rule cache: %w", err)
	}
	env, err := newEnv()
	if err != nil {
		return nil, fmt.Errorf("rule environment: %w", err)
	}
	return &Compiler{env: env, cache: cache}, nil
}

// Rule is a compiled rule. It does not change and is safe for concurrent use.
type Rule struct {
	env *cel.Env
	ast *cel.Ast
}

// Compile returns the rule of src, from the cache when it holds it. It
// returns an error that wraps ErrRule for a rule that is refused.
func (c *Compiler) Compile(src string) (*Rule, error) {
	if r, ok := c.cache.Get(src); ok {
		return r, nil
	}
	r, err := c.CompileUncached(src)
	if err != nil {
		return nil, err
	}
	c.cache.Add(src, r)
	return r, nil
}

// CompileUncached is Compile that neither reads nor fills the cache, for
// expressions that are only tried out.
func (c *Compiler) CompileUncached(src string) (*Rule, error) {
	if len(src) > maxExpressionLength {
		return nil, refuse("longer than %d characters", maxExpressionLength)
	}
	ast, iss := c.env.Compile(src)
	if iss.Err() != nil {
		return nil, refuse("%v", iss.Err())
	}
	if !ast.OutputType().IsExactType(cel.BoolType) {
		return nil, refuse("a rule must be a bool, not a %s", ast.OutputType())
	}
	if err := checkTypes(ast); err != nil {
		return nil, err
	}
	if err := checkArguments(ast); err != nil {
		return nil, err
	}
	cost, err := c.env.EstimateCost(ast, costs{})
	if err != nil {
		return nil, refuse("%v", err)
	}
	if cost.Max > costLimit {
		return nil, refuse("may cost up to %d, over the limit %d", cost.Max, costLimit)
	}
	return &Rule{env: c.env, ast: ast}, nil
}

// checkTypes refuses maps, messages, lists that hold other lists and values of
// no fixed type. A comparison of nested lists walks every path through them,
// whose number doubles with each level, for the cost of one comparison.
func checkTypes(a *cel.Ast) error {
	native := a.NativeRep()
	var failed error
	celast.PreOrderVisit(native.Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if k := e.Kind(); failed == nil && (k == celast.MapKind || k == celast.StructKind) {
			failed = refuse("maps and messages are not allowed")
		}
	}))
	for _, t := range native.TypeMap() {
		if failed != nil {
			break
		}
		switch t.Kind() {
		case types.ListKind:
			if params := t.Parameters(); len(params) != 1 || !scalar(params[0].Kind()) {
				failed = refuse("a list may hold only numbers, strings, bytes and bools of one type")
			}
		case types.MapKind, types.StructKind, types.DynKind, types.AnyKind:
			failed = refuse("a value of type %s is not allowed", t)
		}
	}
	return failed
}

func scalar(k types.Kind) bool {
	switch k {
	case types.BoolKind, types.IntKind, types.UintKind, types.DoubleKind, types.StringKind, types.BytesKind:
		return true
	}
	return false
}

// checkArguments refuses what can be told of the window functions' arguments
// before they are evaluated.
func checkArguments(a *cel.Ast) error {
	var failed error
	celast.PreOrderVisit(a.NativeRep().Expr(), celast.NewExprVisitor(func(e celast.Expr) {
		if failed != nil || e.Kind() != celast.CallKind {
			return
		}
		call := e.AsCall()
		name := call.FunctionName()
		if name != fnWindowAvg && name != fnZScore && name != fnTxCountInWindow || len(call.Args()) != 2 {
			return
		}
		first, constant := literal(call.Args()[0]).(types.String)
		switch {
		case name != fnTxCountInWindow && !constant:
			failed = refuse("the metric of %s must be a constant string", name)
		case name != fnTxCountInWindow && !slices.Contains(metrics, Metric(first)):
			failed = refuse("unknown metric %q, not one of %s", string(first), metricNames())
		case name == fnTxCountInWindow && constant && !isAddress(string(first)):
			failed = refuse("the subject of %s must be a 0x address", name)
		}
		if n, ok := literal(call.Args()[1]).(types.Int); ok && failed == nil {
			if int64(n) < minBlocks(name) || int64(n) > MaxWindowBlocks {
				failed = refuse("the window of %s must be %d to %d blocks, not %d", name, minBlocks(name), MaxWindowBlocks, int64(n))
			}
		}
	}))
	return failed
}

// literal is the value of a constant expression, nil for another one.
func literal(e celast.Expr) ref.Val {
	if e.Kind() != celast.LiteralKind {
		return nil
	}
	return e.AsLiteral()
}

// minBlocks is the smallest window: one block has no deviation.
func minBlocks(function string) int64 {
	if function == fnZScore {
		return 2
	}
	return 1
}

func isAddress(s string) bool { return strings.HasPrefix(s, "0x") && common.IsHexAddress(s) }

func metricNames() string {
	names := make([]string, len(metrics))
	for i, m := range metrics {
		names[i] = string(m)
	}
	return strings.Join(names, ", ")
}

// library is the standard library without what a rule has no use for and what
// would let a step grow with the data: joining strings, bytes and lists (and
// so map and filter), regular expressions, dyn and the time conversions.
func library() cel.EnvOption {
	return cel.StdLib(cel.StdLibSubset(celenv.NewLibrarySubset().
		AddExcludedMacros("map", "filter").
		AddExcludedFunctions(
			celenv.NewFunction(operators.Add,
				celenv.NewOverload(overloads.AddString, nil, nil),
				celenv.NewOverload(overloads.AddBytes, nil, nil),
				celenv.NewOverload(overloads.AddList, nil, nil)),
			celenv.NewFunction(overloads.Matches),
			celenv.NewFunction("dyn"),
			celenv.NewFunction(overloads.TypeConvertTimestamp),
			celenv.NewFunction(overloads.TypeConvertDuration),
		)))
}

// newEnv declares the variables and functions of a rule. The window functions
// get their implementation for each evaluation.
func newEnv() (*cel.Env, error) {
	opts := []cel.EnvOption{
		library(),
		cel.EagerlyValidateDeclarations(false),
		cel.Variable("block.number", cel.UintType),
		cel.Variable("block.time", cel.UintType),
		cel.Variable("block.hash", cel.StringType),
		cel.Variable("chain.id", cel.UintType),
		cel.Function(fnBigCmp,
			cel.Overload("bigCmp_string_string", []*cel.Type{cel.StringType, cel.StringType}, cel.IntType, cel.BinaryBinding(bigCmp)),
			cel.Overload("bigCmp_string_int", []*cel.Type{cel.StringType, cel.IntType}, cel.IntType, cel.BinaryBinding(bigCmp)),
			cel.Overload("bigCmp_string_uint", []*cel.Type{cel.StringType, cel.UintType}, cel.IntType, cel.BinaryBinding(bigCmp)),
		),
	}
	for _, f := range windowFunctions {
		opts = append(opts, cel.Function(f.name,
			cel.Overload(f.overload, []*cel.Type{cel.StringType, cel.IntType}, f.result)))
	}
	return cel.NewCustomEnv(opts...)
}

// bigCmp is that of the notification expressions, on strings of at most
// maxIntegerLength characters.
func bigCmp(a, b ref.Val) ref.Val {
	x, xok := integer(a)
	y, yok := integer(b)
	if !xok || !yok {
		return types.WrapErr(badArgument("bigCmp needs integers of at most %d characters", maxIntegerLength))
	}
	return types.Int(x.Cmp(y))
}

func integer(v ref.Val) (*big.Int, bool) {
	switch x := v.(type) {
	case types.String:
		if len(x) > maxIntegerLength {
			return nil, false
		}
		return new(big.Int).SetString(strings.TrimSpace(string(x)), 0)
	case types.Int:
		return big.NewInt(int64(x)), true
	case types.Uint:
		return new(big.Int).SetUint64(uint64(x)), true
	}
	return nil, false
}

// bigCmpCost grows with the length of the strings bigCmp is given.
func bigCmpCost(length uint64) uint64 { return 1 + length/10 }

// costs gives the window functions a cost that grows with their window, for
// the estimate and for the evaluation.
type costs struct{}

var (
	_ checker.CostEstimator           = costs{}
	_ interpreter.ActualCostEstimator = costs{}
)

func isWindowFunction(name string) bool {
	return name == fnWindowAvg || name == fnZScore || name == fnTxCountInWindow
}

func callCost(blocks uint64) uint64 { return windowCost + blockCost*blocks }

// EstimateSize implements checker.CostEstimator.
func (costs) EstimateSize(checker.AstNode) *checker.SizeEstimate {
	return &checker.SizeEstimate{Min: 0, Max: stringSize}
}

// EstimateCallCost implements checker.CostEstimator. A window that is not a
// constant counts as the largest.
func (costs) EstimateCallCost(function, _ string, _ *checker.AstNode, args []checker.AstNode) *checker.CallEstimate {
	if function == fnBigCmp {
		// A longer string is refused before it is read.
		return &checker.CallEstimate{CostEstimate: checker.CostEstimate{Min: 1, Max: bigCmpCost(2 * maxIntegerLength)}}
	}
	if !isWindowFunction(function) || len(args) != 2 {
		return nil
	}
	blocks := uint64(MaxWindowBlocks)
	if n, ok := literal(args[1].Expr()).(types.Int); ok && n >= 0 {
		blocks = min(uint64(n), MaxWindowBlocks)
	}
	cost := callCost(blocks)
	// A decimal string of a sum of uint256 values stays below 100 characters.
	return &checker.CallEstimate{
		CostEstimate: checker.CostEstimate{Min: cost, Max: cost},
		ResultSize:   &checker.SizeEstimate{Min: 0, Max: 100},
	}
}

// CallCost implements interpreter.ActualCostEstimator.
func (costs) CallCost(function, _ string, args []ref.Val, _ ref.Val) *uint64 {
	if function == fnBigCmp {
		var length uint64
		for _, a := range args {
			if s, ok := a.(types.String); ok {
				length += uint64(len(s))
			}
		}
		cost := bigCmpCost(length)
		return &cost
	}
	if !isWindowFunction(function) || len(args) != 2 {
		return nil
	}
	var blocks uint64
	if n, ok := args[1].(types.Int); ok && n > 0 {
		blocks = min(uint64(n), MaxWindowBlocks)
	}
	cost := callCost(blocks)
	return &cost
}

// Eval reports whether the rule holds for block at of chain chainID, with the
// windows of source. An error is not a false result: the rule was not judged.
func (r *Rule) Eval(ctx context.Context, source WindowSource, chainID uint64, at Block) (bool, error) {
	e := &evaluation{ctx: ctx, source: source, at: at, series: map[seriesKey]Series{}, counts: map[countKey]uint64{}}
	program, err := r.program(e)
	if err != nil {
		return false, &ruleError{kind: ErrEval, cause: err}
	}
	out, _, err := program.ContextEval(ctx, variables(chainID, at))
	// A failed read fails the rule also where CEL would have gone on without it.
	switch {
	case e.failed != nil:
		return false, e.failed
	case ctx.Err() != nil:
		return false, ctx.Err()
	case err != nil:
		return false, evalError(err)
	}
	holds, ok := out.Value().(bool)
	if !ok {
		return false, &ruleError{kind: ErrEval, cause: fmt.Errorf("a %s, not a bool", out.Type().TypeName())}
	}
	return holds, nil
}

// program binds the window functions to e and plans the rule.
func (r *Rule) program(e *evaluation) (cel.Program, error) {
	implementations := []func(ref.Val, ref.Val) ref.Val{e.windowAvg, e.zScore, e.txCountInWindow}
	opts := make([]cel.EnvOption, len(windowFunctions))
	for i, f := range windowFunctions {
		opts[i] = cel.Function(f.name, cel.Overload(f.overload, []*cel.Type{cel.StringType, cel.IntType}, f.result,
			cel.BinaryBinding(implementations[i])))
	}
	env, err := r.env.Extend(opts...)
	if err != nil {
		return nil, fmt.Errorf("bind window functions: %w", err)
	}
	program, err := env.Program(r.ast, cel.CostTracking(costs{}), cel.CostLimit(costLimit),
		cel.InterruptCheckFrequency(interruptFrequency))
	if err != nil {
		return nil, fmt.Errorf("plan rule: %w", err)
	}
	return program, nil
}

func variables(chainID uint64, at Block) map[string]any {
	return map[string]any{
		"block.number": at.Number,
		"block.time":   at.Time,
		"block.hash":   strings.ToLower(at.Hash.Hex()),
		"chain.id":     chainID,
	}
}

// ruleError is a failure of an evaluation other than of a read. Its text is
// that of its kind, with a detail written here; the library's own error stays
// in the chain for the log.
type ruleError struct {
	kind   error
	detail string
	cause  error
}

func (e *ruleError) Error() string {
	if e.detail == "" {
		return e.kind.Error()
	}
	return e.kind.Error() + ": " + e.detail
}

func (e *ruleError) Unwrap() []error {
	if e.cause == nil {
		return []error{e.kind}
	}
	return []error{e.kind, e.cause}
}

// FixedText keeps the text for internal/publicerror.
func (e *ruleError) FixedText() {}

func badArgument(format string, args ...any) error {
	return &ruleError{kind: ErrArgument, detail: fmt.Sprintf(format, args...)}
}

// evalError names the failure CEL ended an evaluation with.
func evalError(err error) error {
	var known *ruleError
	if errors.As(err, &known) {
		return known
	}
	kind := ErrEval
	var cancelled interpreter.EvalCancelledError
	switch {
	case errors.As(err, &cancelled) && cancelled.Cause == interpreter.CostLimitExceeded:
		kind = ErrCostLimit
	case err.Error() == "division by zero" || err.Error() == "modulus by zero":
		kind = ErrDivisionByZero
	}
	return &ruleError{kind: kind, cause: err}
}

type seriesKey struct {
	metric Metric
	blocks uint64
}

type countKey struct {
	subject common.Address
	blocks  uint64
}

// evaluation is the state of one Eval.
type evaluation struct {
	ctx    context.Context
	source WindowSource
	at     Block
	series map[seriesKey]Series
	counts map[countKey]uint64
	failed error // the first failure of a window function
}

func (e *evaluation) fail(err error) ref.Val {
	if e.failed == nil {
		e.failed = err
	}
	return types.NewErr("%s", e.failed)
}

// window checks the window argument and that another read is allowed.
func (e *evaluation) window(function string, v ref.Val) (uint64, error) {
	n, ok := v.(types.Int)
	if !ok || int64(n) < minBlocks(function) || int64(n) > MaxWindowBlocks {
		return 0, badArgument("the window of %s must be %d to %d blocks", function, minBlocks(function), MaxWindowBlocks)
	}
	return uint64(n), nil
}

func (e *evaluation) read() error {
	if e.failed != nil {
		return e.failed
	}
	if len(e.series)+len(e.counts) >= MaxReads {
		return fmt.Errorf("%w: more than %d different windows", ErrReadLimit, MaxReads)
	}
	return e.ctx.Err()
}

func (e *evaluation) seriesOf(function string, metric, blocks ref.Val) (Series, uint64, error) {
	n, err := e.window(function, blocks)
	if err != nil {
		return Series{}, 0, err
	}
	name, ok := metric.(types.String)
	if !ok {
		return Series{}, 0, badArgument("the metric of %s", function)
	}
	key := seriesKey{Metric(name), n}
	if s, ok := e.series[key]; ok {
		return s, n, nil
	}
	if err := e.read(); err != nil {
		return Series{}, 0, err
	}
	s, err := e.source.Series(e.ctx, e.at, key.metric, n)
	if err != nil {
		return Series{}, 0, fixedError(err)
	}
	e.series[key] = s
	return s, n, nil
}

func (e *evaluation) windowAvg(metric, blocks ref.Val) ref.Val {
	s, _, err := e.seriesOf(fnWindowAvg, metric, blocks)
	if err != nil {
		return e.fail(err)
	}
	return types.String(average(s.Window).String())
}

func (e *evaluation) zScore(metric, blocks ref.Val) ref.Val {
	s, n, err := e.seriesOf(fnZScore, metric, blocks)
	if err != nil {
		return e.fail(err)
	}
	if uint64(len(s.Window)) < n {
		return types.Int(0)
	}
	if s.Current == nil {
		return e.fail(ErrMissingValue)
	}
	return types.Int(zScore(s.Current, s.Window))
}

func (e *evaluation) txCountInWindow(subject, blocks ref.Val) ref.Val {
	n, err := e.window(fnTxCountInWindow, blocks)
	if err != nil {
		return e.fail(err)
	}
	s, ok := subject.(types.String)
	if !ok || !isAddress(string(s)) {
		return e.fail(badArgument("the subject of %s must be a 0x address", fnTxCountInWindow))
	}
	key := countKey{common.HexToAddress(string(s)), n}
	count, ok := e.counts[key]
	if !ok {
		if err := e.read(); err != nil {
			return e.fail(err)
		}
		if count, err = e.source.TxCount(e.ctx, e.at, key.subject, n); err != nil {
			return e.fail(fixedError(err))
		}
		e.counts[key] = count
	}
	return types.Int(int64(count)) //nolint:gosec // at most the rows of one window
}

// fixedError keeps the errors of a WindowSource whose text is written for the
// caller of a rule and hides the text of any other.
func fixedError(err error) error {
	for _, known := range []error{ErrMissingBlocks, ErrBlockChanged, ErrMissingValue, ErrReadLimit, ErrArgument} {
		if errors.Is(err, known) {
			return err
		}
	}
	var read *readError
	if errors.As(err, &read) {
		return err
	}
	return sourceError(err)
}
