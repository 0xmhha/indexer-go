package celrule

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func compiler(t *testing.T) *Compiler {
	t.Helper()
	c, err := NewCompiler(DefaultCacheSize)
	require.NoError(t, err)
	return c
}

func eval(t *testing.T, f *fakeReader, at Block, src string) (bool, error) {
	t.Helper()
	r, err := compiler(t).Compile(src)
	require.NoError(t, err, src)
	return r.Eval(context.Background(), NewRelationalSource(f), 7, at)
}

func holds(t *testing.T, f *fakeReader, at Block, src string) {
	t.Helper()
	got, err := eval(t, f, at, src)
	require.NoError(t, err, src)
	assert.True(t, got, src)
}

func TestCompileAccepts(t *testing.T) {
	c := compiler(t)
	for _, src := range []string{
		`bigCmp(windowAvg("tx_count", 1), 10) > 0`,
		`bigCmp(windowAvg("native_value", 1000), "1000000000000000000000") >= 0`,
		`zScore("gas_used", 100) > 6000000 && zScore("failed_tx_count", 2) > 0`,
		`txCountInWindow("0x00000000000000000000000000000000000000aA", 10) > 3`,
		`txCountInWindow(block.hash, 10) > 3`,
		`zScore("tx_count", int(block.number)) > 0`,
		`block.number > 1u && block.time > 0u && chain.id == 7u && block.hash != ""`,
	} {
		_, err := c.Compile(src)
		assert.NoError(t, err, src)
	}
}

func TestCompileRefuses(t *testing.T) {
	c := compiler(t)
	for src, reason := range map[string]string{
		`windowAvg("tx_count", 10)`:               "must be a bool",
		`zScore("gas", 10) > 0`:                   "unknown metric",
		`zScore("tx_count; DROP", 10) > 0`:        "unknown metric",
		`zScore(block.hash, 10) > 0`:              "constant string",
		`zScore("tx_count", 1001) > 0`:            "2 to 1000 blocks",
		`zScore("tx_count", 1) > 0`:               "2 to 1000 blocks",
		`bigCmp(windowAvg("tx_count", 0), 1) > 0`: "1 to 1000 blocks",
		`txCountInWindow("0x01", 10) > 0`:         "0x address",
		`txCountInWindow(block.hash, -1) > 0`:     "1 to 1000 blocks",
		// A window that is not a constant counts as the largest one.
		`zScore("tx_count", int(block.number)) + zScore("gas_used", int(block.number)) + ` +
			`zScore("native_value", int(block.number)) + zScore("failed_tx_count", int(block.number)) + ` +
			`zScore("tx_count", int(block.number) + 1) > 0`: "over the limit",
		`[1, 2, 3, 4, 5].all(i, zScore("tx_count", 1000) > i)`: "over the limit",
		`zScore("tx_count", 1000) + zScore("gas_used", 1000) + zScore("native_value", 1000) + ` +
			`zScore("failed_tx_count", 1000) + zScore("tx_count", 999) > 0`: "over the limit",
		`log.index > 0u`:                            "undeclared reference",
		`"a" + "b" == "ab"`:                         "no matching overload",
		`b"a" + b"b" == b"ab"`:                      "no matching overload",
		`([1] + [2]).size() == 2`:                   "no matching overload",
		`"a".matches("a")`:                          "undeclared reference",
		`dyn(1) == 1`:                               "undeclared reference",
		`timestamp(1).getSeconds() == 1`:            "undeclared reference",
		`duration("1s").getSeconds() == 1`:          "undeclared reference",
		`[1].map(i, i).size() == 1`:                 "undeclared reference",
		`[1].filter(i, true).size() == 1`:           "undeclared reference",
		`[[1]] == [[1]]`:                            "a list may hold only",
		`[1].exists(a, [[a, a]].exists(b, b == b))`: "a list may hold only",
		`[1, "a"].size() == 2`:                      "a list may hold only",
		`{"a": 1}.size() == 1`:                      "maps and messages",
		`google.protobuf.Int64Value{value: 1} == 1`: "maps and messages",
		strings.Repeat("true && ", 300) + "true":    "longer than",
	} {
		_, err := c.Compile(src)
		require.ErrorIs(t, err, ErrRule, src)
		assert.Contains(t, err.Error(), reason, src)
		assert.Equal(t, err.Error(), publicerror.Text(err), "the reason reaches the caller")
	}
}

func TestCompileCache(t *testing.T) {
	c, err := NewCompiler(2)
	require.NoError(t, err)
	const src = `zScore("tx_count", 10) > 0`
	first, err := c.CompileUncached(src)
	require.NoError(t, err)
	assert.Zero(t, c.cache.Len(), "a dry run leaves no entry")
	cached, err := c.Compile(src)
	require.NoError(t, err)
	assert.NotSame(t, first, cached)
	again, err := c.Compile(src)
	require.NoError(t, err)
	assert.Same(t, cached, again)
	for i := range 5 {
		_, err := c.Compile(fmt.Sprintf("block.number > %du", i))
		require.NoError(t, err)
	}
	assert.Equal(t, 2, c.cache.Len())
	_, err = c.Compile("1")
	require.Error(t, err)
	assert.Equal(t, 2, c.cache.Len(), "a refused rule is not kept")

	_, err = NewCompiler(0)
	require.Error(t, err)
}

// The window is the blocks before the evaluated one: neither it nor a later
// block counts in an average.
func TestWindow(t *testing.T) {
	f := chain(0, 6)
	tx := fakeTx{from: addr(1), to: addr(2), value: big.NewInt(0), gas: big.NewInt(21000)}
	for block, n := range map[uint64]int{0: 9, 1: 2, 2: 4, 3: 6, 4: 100, 5: 50} {
		for range n {
			f.add(block, tx)
		}
	}
	holds(t, f, blockAt(4), `windowAvg("tx_count", 3) == "4"`)
	holds(t, f, blockAt(4), `windowAvg("tx_count", 2) == "5"`)
	holds(t, f, blockAt(4), `windowAvg("gas_used", 3) == "84000"`)
	// Rounded down: (9+2+4)/3.
	holds(t, f, blockAt(3), `windowAvg("tx_count", 3) == "5"`)
	// A window that begins before the first block holds what there is.
	holds(t, f, blockAt(2), `windowAvg("tx_count", 1000) == "5"`)
	holds(t, f, blockAt(0), `windowAvg("tx_count", 10) == "0" && txCountInWindow("0x0000000000000000000000000000000000000001", 10) == 0`)
	// The store does not start at block 0.
	late := chain(100, 103)
	late.add(100, tx, tx)
	holds(t, late, blockAt(102), `windowAvg("tx_count", 50) == "1"`)
	holds(t, late, blockAt(100), `windowAvg("tx_count", 50) == "0"`)
	// An empty block counts as zero.
	holds(t, f, blockAt(6), `windowAvg("tx_count", 2) == "75" && windowAvg("tx_count", 6) == "28"`)
}

func TestMissingBlocks(t *testing.T) {
	const src = `windowAvg("tx_count", 5) == "0"`
	without := func(n uint64) *fakeReader {
		f := chain(0, n-1)
		f.tables["blocks"] = append(f.tables["blocks"], chain(n+1, 10).tables["blocks"]...)
		return f
	}
	for name, c := range map[string]struct {
		f  *fakeReader
		at Block
	}{
		"inside the window":       {without(7), blockAt(9)},
		"the start of the window": {without(4), blockAt(9)},
		"the block before":        {without(8), blockAt(9)},
	} {
		got, err := eval(t, c.f, c.at, src)
		assert.ErrorIs(t, err, ErrMissingBlocks, name)
		assert.False(t, got)
		_, err = eval(t, c.f, c.at, `txCountInWindow("0x0000000000000000000000000000000000000001", 5) == 0`)
		assert.ErrorIs(t, err, ErrMissingBlocks, name)
	}
	holds(t, without(3), blockAt(9), src) // below the window
}

// An evaluated block that is not stored, as one rolled back and not indexed
// again yet, or that another block replaced, is not a lasting gap.
func TestEvaluatedBlockNotStored(t *testing.T) {
	other := blockAt(5)
	other.Hash = hashOf(99)
	first := blockAt(0) // an empty window
	first.Hash = hashOf(99)
	for name, c := range map[string]struct {
		f  *fakeReader
		at Block
	}{
		"rolled back":     {chain(0, 8), blockAt(9)},
		"nothing stored":  {chain(20, 30), blockAt(9)},
		"another block":   {chain(0, 9), other},
		"an empty window": {chain(0, 9), first},
	} {
		for _, src := range []string{
			`windowAvg("tx_count", 5) == "0"`,
			`txCountInWindow("0x0000000000000000000000000000000000000001", 5) == 0`,
		} {
			_, err := eval(t, c.f, c.at, src)
			assert.ErrorIs(t, err, ErrBlockChanged, "%s: %s", name, src)
			assert.NotErrorIs(t, err, ErrMissingBlocks, name)
		}
		assert.LessOrEqual(t, c.f.calls, 2, "refused by the first read of each")
	}
}

// The blocks are read in several transactions: a block replaced between two of
// them fails the evaluation.
func TestBlockReplacedWhileReading(t *testing.T) {
	for _, src := range []string{
		`windowAvg("tx_count", 2) == "0"`,
		`txCountInWindow("0x0000000000000000000000000000000000000001", 2) == 0`,
	} {
		for name, replace := range map[string]func(*fakeReader){
			"replaced": func(f *fakeReader) { f.tables["blocks"][2]["hash"] = hashOf(99).Bytes() },
			"removed":  func(f *fakeReader) { f.tables["blocks"] = f.tables["blocks"][:2] },
		} {
			f := chain(0, 3)
			f.before = func(call int) {
				if call == 2 {
					replace(f)
				}
			}
			_, err := eval(t, f, blockAt(2), src)
			assert.ErrorIs(t, err, ErrBlockChanged, "%s: %s", name, src)
		}
	}
}

// A block without a value fails what reads it and nothing else.
func TestMissingValueOfTheEvaluatedBlock(t *testing.T) {
	f := chain(0, 3)
	gas := fakeTx{from: addr(1), to: addr(2), gas: big.NewInt(5), value: big.NewInt(5)}
	f.add(0, gas)
	f.add(1, gas)
	f.add(2, fakeTx{from: addr(1), to: addr(2)})
	for _, metric := range []string{"gas_used", "native_value"} {
		holds(t, f, blockAt(2), `windowAvg("`+metric+`", 2) == "5"`)
		_, err := eval(t, f, blockAt(2), `zScore("`+metric+`", 2) == 0`)
		assert.ErrorIs(t, err, ErrMissingValue, metric)
		// The window is short, so the block's value is not used.
		holds(t, f, blockAt(2), `zScore("`+metric+`", 3) == 0`)
	}
}

func TestZScore(t *testing.T) {
	values := func(n ...int64) []*big.Int {
		out := make([]*big.Int, len(n))
		for i, v := range n {
			out[i] = big.NewInt(v)
		}
		return out
	}
	assert.EqualValues(t, 3_000_000, zScore(big.NewInt(30), values(10, 20)))
	assert.EqualValues(t, -3_000_000, zScore(big.NewInt(0), values(10, 20)))
	assert.EqualValues(t, 0, zScore(big.NewInt(30), values(10, 10, 10)), "no deviation")
	assert.EqualValues(t, 0, zScore(big.NewInt(30), nil))
	// 23/sqrt(14) = 6.1469..., rounded toward zero.
	z := big.NewInt(int64(zScore(big.NewInt(10), values(1, 2, 4))))
	want := new(big.Int).Mul(big.NewInt(23_000_000), big.NewInt(23_000_000))
	below := new(big.Int).Mul(z, z)
	above := new(big.Int).Add(z, big.NewInt(1))
	above.Mul(above, above)
	assert.LessOrEqual(t, below.Mul(below, big.NewInt(14)).Cmp(want), 0)
	assert.Positive(t, above.Mul(above, big.NewInt(14)).Cmp(want))
	huge := new(big.Int).Lsh(big.NewInt(1), 300)
	assert.EqualValues(t, math.MaxInt64, zScore(huge, values(1, 2)))
	assert.EqualValues(t, math.MinInt64, zScore(new(big.Int).Neg(huge), values(1, 2)))
	// Above 64 bits the result is that of the small values.
	wei := new(big.Int).Exp(big.NewInt(10), big.NewInt(30), nil)
	times := func(n int64) *big.Int { return new(big.Int).Mul(wei, big.NewInt(n)) }
	assert.EqualValues(t, 3_000_000, zScore(times(30), []*big.Int{times(10), times(20)}))
}

func TestZScoreRule(t *testing.T) {
	f := chain(10, 13)
	wei := new(big.Int).Exp(big.NewInt(10), big.NewInt(30), nil)
	value := func(n int64) fakeTx {
		return fakeTx{from: addr(1), to: addr(2), value: new(big.Int).Mul(wei, big.NewInt(n)), gas: big.NewInt(1)}
	}
	f.add(10, value(10))
	f.add(11, value(20))
	f.add(12, value(30))
	failed := value(1000)
	failed.failed = true
	f.add(12, failed, value(0))
	holds(t, f, blockAt(12), `zScore("native_value", 2) == 3000000`)
	holds(t, f, blockAt(12), `windowAvg("native_value", 2) == "15000000000000000000000000000000"`)
	holds(t, f, blockAt(12), `bigCmp(windowAvg("native_value", 2), "14999999999999999999999999999999") > 0`)
	// The window does not hold the three blocks asked for.
	holds(t, f, blockAt(12), `zScore("native_value", 3) == 0`)
	holds(t, f, blockAt(13), `windowAvg("failed_tx_count", 1) == "1"`)
}

func TestTxCountInWindow(t *testing.T) {
	f := chain(0, 5)
	f.add(1, fakeTx{from: addr(1), to: addr(2)})
	f.add(2, fakeTx{from: addr(2), to: addr(1), failed: true}, fakeTx{from: addr(3), to: addr(3)})
	f.add(3, fakeTx{from: addr(1), to: addr(1)})
	f.add(4, fakeTx{from: addr(1), to: addr(2)})
	const one = `"0x0000000000000000000000000000000000000001"`
	holds(t, f, blockAt(4), `txCountInWindow(`+one+`, 10) == 3`)
	holds(t, f, blockAt(4), `txCountInWindow(`+one+`, 2) == 2`)
	holds(t, f, blockAt(1), `txCountInWindow(`+one+`, 10) == 0`)
}

func TestMissingValue(t *testing.T) {
	f := chain(0, 3)
	f.add(1, fakeTx{from: addr(1), to: addr(2)})
	for _, src := range []string{`windowAvg("gas_used", 2) == "0"`, `windowAvg("native_value", 2) == "0"`} {
		_, err := eval(t, f, blockAt(2), src)
		assert.ErrorIs(t, err, ErrMissingValue, src)
	}
	holds(t, f, blockAt(2), `windowAvg("tx_count", 1) == "1"`)
}

func TestEqualCallsReadOnce(t *testing.T) {
	f := chain(0, 20)
	f.add(3, fakeTx{from: addr(1), to: addr(2)})
	holds(t, f, blockAt(10), `zScore("tx_count", 5) <= 0 && windowAvg("tx_count", 5) == "0" && `+
		`windowAvg("tx_count", 5) != "1" && zScore("tx_count", 5) <= 0`)
	// The blocks, one page of transactions and the block again.
	assert.Equal(t, 3, f.calls)
}

func TestReadLimits(t *testing.T) {
	calls := make([]string, MaxReads+1)
	for i := range calls {
		calls[i] = fmt.Sprintf(`txCountInWindow("0x0000000000000000000000000000000000000001", %d) == 0`, i+1)
	}
	f := chain(0, 20)
	holds(t, f, blockAt(10), strings.Join(calls[:MaxReads], " && "))
	_, err := eval(t, f, blockAt(10), strings.Join(calls, " && "))
	assert.ErrorIs(t, err, ErrReadLimit)

	busy := chain(0, 2)
	txs := make([]fakeTx, maxPages*200)
	for i := range txs {
		txs[i] = fakeTx{from: addr(1), to: addr(2)}
	}
	busy.add(0, txs...)
	holds(t, busy, blockAt(1), `windowAvg("tx_count", 1) == "20000"`)
	busy.add(1, txs[0])
	_, err = eval(t, busy, blockAt(1), `windowAvg("tx_count", 1) == "0"`)
	assert.ErrorIs(t, err, ErrReadLimit)
}

func TestRunTimeArguments(t *testing.T) {
	f := chain(0, 3)
	for _, src := range []string{
		`zScore("tx_count", int(block.number) + 999) > 0`, // 1,001
		`zScore("tx_count", int(block.number) - 1) > 0`,   // 1
		`zScore("tx_count", int(block.number) + 2000) > 0`,
		`windowAvg("tx_count", int(block.number) - 2) == "0"`,
		`txCountInWindow(block.hash, 2) == 0`,
	} {
		_, err := eval(t, f, blockAt(2), src)
		assert.ErrorIs(t, err, ErrArgument, src)
		assert.Equal(t, err.Error(), publicerror.Text(err), src)
	}
	assert.Zero(t, f.calls)
	holds(t, f, blockAt(2), `zScore("tx_count", int(block.number) + 998) == 0`)
}

// countingSource counts the reads and may do something in the first one.
type countingSource struct {
	WindowSource
	reads int
	first func()
}

func (s *countingSource) read() {
	if s.reads++; s.reads == 1 && s.first != nil {
		s.first()
	}
}

func (s *countingSource) Series(ctx context.Context, at Block, m Metric, blocks uint64) (Series, error) {
	s.read()
	return s.WindowSource.Series(ctx, at, m, blocks)
}

func (s *countingSource) TxCount(ctx context.Context, at Block, subject common.Address, blocks uint64) (uint64, error) {
	s.read()
	return s.WindowSource.TxCount(ctx, at, subject, blocks)
}

func TestEqualCountsReadOnce(t *testing.T) {
	source := &countingSource{WindowSource: NewRelationalSource(chain(0, 3))}
	r, err := compiler(t).Compile(`txCountInWindow("0x00000000000000000000000000000000000000aa", 2) == 0 && ` +
		`txCountInWindow("0x00000000000000000000000000000000000000AA", 2) == 0`)
	require.NoError(t, err)
	got, err := r.Eval(context.Background(), source, 1, blockAt(2))
	require.NoError(t, err)
	assert.True(t, got)
	assert.Equal(t, 1, source.reads)
}

// Nothing is read after a read failed or the context ended, also where CEL
// goes on.
func TestNoReadAfterFailure(t *testing.T) {
	r, err := compiler(t).Compile(`zScore("tx_count", 2) > 0 || zScore("tx_count", 3) > 0 || ` +
		`txCountInWindow("0x0000000000000000000000000000000000000001", 2) > 0`)
	require.NoError(t, err)

	f := chain(0, 3)
	f.err["transactions"] = port.ErrQueryTimeout
	source := &countingSource{WindowSource: NewRelationalSource(f)}
	_, err = r.Eval(context.Background(), source, 1, blockAt(2))
	assert.ErrorIs(t, err, port.ErrQueryTimeout)
	assert.Equal(t, 1, source.reads)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	source = &countingSource{WindowSource: NewRelationalSource(chain(0, 3)), first: cancel}
	_, err = r.Eval(ctx, source, 1, blockAt(2))
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, source.reads)
}

// A failed read is an error of the rule, not a false or a true result, also
// where CEL would not need the value, and it says nothing of the store.
func TestReadFailures(t *testing.T) {
	for name, src := range map[string]string{
		"alone":     `zScore("tx_count", 2) > 0`,
		"or true":   `zScore("tx_count", 2) > 0 || true`,
		"and false": `txCountInWindow("0x0000000000000000000000000000000000000001", 2) > 0 && false`,
	} {
		f := chain(0, 3)
		f.err["transactions"] = port.ErrQueryTimeout
		got, err := eval(t, f, blockAt(2), src)
		assert.ErrorIs(t, err, port.ErrQueryTimeout, name)
		assert.False(t, got, name)

		driver := &port.StoreError{Cause: errors.New("relation secret_table of host-placeholder")}
		f.err["transactions"] = driver
		_, err = eval(t, f, blockAt(2), src)
		require.ErrorIs(t, err, ErrRead, name)
		assert.ErrorIs(t, err, driver, "the log has the cause")
		for _, text := range []string{err.Error(), publicerror.Text(err)} {
			assert.NotContains(t, text, "secret_table", name)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := compiler(t).Compile(`zScore("tx_count", 2) > 0 || true`)
	require.NoError(t, err)
	_, err = r.Eval(ctx, NewRelationalSource(chain(0, 3)), 1, blockAt(2))
	assert.ErrorIs(t, err, context.Canceled)
}

func TestCostsAgree(t *testing.T) {
	assert.EqualValues(t, windowCost+blockCost*MaxWindowBlocks, callCost(MaxWindowBlocks))
	assert.Less(t, callCost(MaxWindowBlocks)*4, uint64(costLimit), "four of the largest windows fit a rule")
	args := func(n int64) []ref.Val { return []ref.Val{types.String("tx_count"), types.Int(n)} }
	assert.EqualValues(t, callCost(MaxWindowBlocks), *costs{}.CallCost(fnZScore, "", args(MaxWindowBlocks), nil))
	assert.EqualValues(t, callCost(10), *costs{}.CallCost(fnZScore, "", args(10), nil))
	long := types.String(strings.Repeat("9", 1000))
	assert.EqualValues(t, bigCmpCost(2000), *costs{}.CallCost(fnBigCmp, "", []ref.Val{long, long}, nil))
	assert.Greater(t, bigCmpCost(2000), bigCmpCost(2))
}

func TestConcurrentUse(t *testing.T) {
	c, err := NewCompiler(2)
	require.NoError(t, err)
	f := chain(0, 6)
	f.add(3, fakeTx{from: addr(1), to: addr(2)})
	source := NewRelationalSource(f)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := c.Compile(fmt.Sprintf(`windowAvg("tx_count", 2) == "%d"`, i%3))
			if !assert.NoError(t, err) {
				return
			}
			got, err := r.Eval(context.Background(), source, 1, blockAt(5))
			assert.NoError(t, err)
			assert.Equal(t, i%3 == 0, got)
		}()
	}
	wg.Wait()
}

// growing doubles a string of nines depth times and compares the result in
// three nested loops.
func growing(digits, depth int, body string) string {
	s := fmt.Sprintf(body, "[1,2,3,4,5,6,7,8,9,10]", depth)
	for i := depth; i > 0; i-- {
		s = fmt.Sprintf("[a%d+a%d].exists(a%d, %s)", i-1, i-1, i, s)
	}
	return fmt.Sprintf(`["%s"].exists(a0, %s)`, strings.Repeat("9", digits), s)
}

// evaluated compiles and evaluates src under a deadline, and returns the error
// of whichever refused it. Both together take far less than the deadline.
func evaluated(t *testing.T, src string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	r, err := compiler(t).Compile(src)
	if err == nil {
		_, err = r.Eval(ctx, NewRelationalSource(chain(0, 3)), 1, blockAt(2))
	}
	assert.Less(t, time.Since(start), 5*time.Second) // room for the race detector
	return err
}

// The work of an expression that the estimate accepts is bounded.
func TestWorkIsBounded(t *testing.T) {
	long := growing(1024, 8, "%[1]s.all(i, %[1]s.all(j, %[1]s.all(m, bigCmp(a%[2]d,m)>0 && bigCmp(a%[2]d,j)>0)))")
	require.Less(t, len(long), maxExpressionLength)
	assert.ErrorContains(t, evaluated(t, long), "no matching overload for '_+_'")
	short := growing(512, 8, "%[1]s.all(i, %[1]s.all(j, bigCmp(a%[2]d,j)>0))")
	assert.ErrorContains(t, evaluated(t, short), "no matching overload for '_+_'")
	// Without a string that grows, bigCmp refuses a long one before it reads it.
	nines := strings.Repeat("9", 1500)
	err := evaluated(t, `["`+nines+`"].exists(a, [1,2,3,4,5,6,7,8,9,10].all(i, bigCmp(a, i) > 0))`)
	assert.ErrorIs(t, err, ErrArgument)
	assert.ErrorIs(t, evaluated(t, `bigCmp("0x`+strings.Repeat("f", maxIntegerLength)+`", 0) > 0`), ErrArgument)
	assert.NoError(t, evaluated(t, `bigCmp("`+strings.Repeat("9", maxIntegerLength)+`", 0) > 0`))
}

// unchecked is a rule compiled without the checks, so that an evaluation can
// pass what the estimate would refuse.
func unchecked(t *testing.T, src string) *Rule {
	t.Helper()
	c := compiler(t)
	ast, iss := c.env.Compile(src)
	require.NoError(t, iss.Err())
	return &Rule{env: c.env, ast: ast}
}

// loop runs body 100,000 times.
func loop(body string) string {
	const ten = "[1,2,3,4,5,6,7,8,9,10]"
	s := body
	for _, v := range []string{"e", "d", "c", "b", "a"} {
		s = ten + ".all(" + v + ", " + s + ")"
	}
	return s
}

func TestCostLimitAtRunTime(t *testing.T) {
	_, err := unchecked(t, loop("a + b > 0")).Eval(context.Background(), nil, 1, blockAt(2))
	assert.ErrorIs(t, err, ErrCostLimit)
	assert.Equal(t, ErrCostLimit.Error(), publicerror.Text(err))
}

// A context that ends stops an evaluation in its loops, before the cost limit.
func TestContextStopsAnEvaluation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	source := &countingSource{WindowSource: NewRelationalSource(chain(0, 3)), first: cancel}
	// The read cancels the context; the loop that follows would pass the cost
	// limit if nothing looked at it.
	r := unchecked(t, `zScore("tx_count", 2) == 0 && `+loop("a + b > 0"))
	program, err := r.program(&evaluation{ctx: ctx, source: source, at: blockAt(2),
		series: map[seriesKey]Series{}, counts: map[countKey]uint64{}})
	require.NoError(t, err)
	_, _, err = program.ContextEval(ctx, variables(1, blockAt(2)))
	assert.ErrorIs(t, err, context.Canceled)
}

func TestArithmeticErrors(t *testing.T) {
	for src, want := range map[string]error{
		`1 / (int(block.number) - 2) > 0`:             ErrDivisionByZero,
		`1 % (int(block.number) - 2) > 0`:             ErrDivisionByZero,
		`bigCmp("abc", 1) > 0`:                        ErrArgument,
		`bigCmp(block.hash, "x") > 0`:                 ErrArgument,
		`9223372036854775807 + int(block.number) > 0`: ErrEval,
		`[1, 2][int(block.number)] > 0`:               ErrEval,
		`int(block.hash) > 0`:                         ErrEval,
	} {
		_, err := eval(t, chain(0, 3), blockAt(2), src)
		require.ErrorIs(t, err, want, src)
		assert.Equal(t, err.Error(), publicerror.Text(err), src)
		assert.True(t, strings.HasPrefix(err.Error(), want.Error()), "%s: %v", src, err)
		assert.NotContains(t, err.Error(), "overflow", "the library's text stays out")
	}
}

// rationalZ is the z-score in exact rationals: the largest number of millionths
// whose square is not above that of the deviations.
func rationalZ(x *big.Int, window []*big.Int) int64 {
	n := big.NewRat(int64(len(window)), 1)
	mean := new(big.Rat)
	for _, v := range window {
		mean.Add(mean, new(big.Rat).SetInt(v))
	}
	mean.Quo(mean, n)
	variance := new(big.Rat)
	for _, v := range window {
		d := new(big.Rat).Sub(new(big.Rat).SetInt(v), mean)
		variance.Add(variance, d.Mul(d, d))
	}
	variance.Quo(variance, n)
	if variance.Sign() == 0 {
		return 0
	}
	d := new(big.Rat).Sub(new(big.Rat).SetInt(x), mean)
	square := new(big.Rat).Mul(d, d)
	square.Mul(square, big.NewRat(anomaly.ScoreScale*anomaly.ScoreScale, 1))
	square.Quo(square, variance)
	low, high := int64(0), int64(1)<<62
	for low < high {
		mid := low + (high-low+1)/2
		if new(big.Rat).SetInt(new(big.Int).Mul(big.NewInt(mid), big.NewInt(mid))).Cmp(square) <= 0 {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return int64(d.Sign()) * low
}

func TestZScoreAgainstRationals(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // reproducible test data
	wei := new(big.Int).Exp(big.NewInt(10), big.NewInt(40), nil)
	for i := range 2000 {
		sample := func() *big.Int {
			v := big.NewInt(r.Int64N(1000))
			if i%2 == 0 { // large amounts that differ a little
				v.Add(v, wei)
			}
			return v
		}
		window := make([]*big.Int, 2+r.IntN(5))
		for j := range window {
			window[j] = sample()
		}
		x := sample()
		require.Equal(t, rationalZ(x, window), int64(zScore(x, window)), "%s over %v", x, window)
	}
}
