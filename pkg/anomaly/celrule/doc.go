// Package celrule compiles and evaluates the anomaly rules an operator writes
// as CEL expressions (https://cel.dev). It is an environment of its own:
// notification settings (internal/notifications) do not have its functions,
// since the fast delivery path evaluates a block before it is stored.
//
// A rule is a bool expression over the block under evaluation:
//
//   - block.number, block.time (uint), block.hash (string)
//   - chain.id (uint)
//   - windowAvg(metric, blocks) string: the average of metric over the window,
//     in whole units rounded down, as a decimal string
//   - zScore(metric, blocks) int: how many deviations metric of the block is
//     above its mean over the window, in millionths (an anomaly.Score)
//   - txCountInWindow(subject, blocks) int: the transactions of the window
//     that subject sent or received, failed ones included
//   - bigCmp(a, b) int: -1, 0 or 1 for integers of any size, given as decimal
//     or 0x strings (b may also be an int or uint)
//
// metric is a constant string, one of the Metric constants. subject is a
// 0x address.
//
// Of the standard functions and macros, a rule has no + on strings, bytes or
// lists, no map or filter, no matches, dyn, timestamp or duration, no maps or
// messages, and no list that holds another.
//
// # The window
//
// The window of blocks n is the n stored blocks before the block under
// evaluation. It does not hold that block, so that a block is judged against
// its past, as package baseline judges a sample before it joins. No block
// after it is read, so the same stored chain gives the same result.
//
//   - A window that begins before the first stored block holds the blocks
//     there are. The first block of the chain has an empty window.
//   - windowAvg of an empty window is "0", txCountInWindow of it is 0.
//   - zScore is 0 unless the window holds all n blocks, and 0 when the metric
//     did not vary in it: there is no deviation to measure by.
//   - A block that is missing between stored blocks fails the evaluation
//     (ErrMissingBlocks).
//   - When the evaluated block is not stored, or another block is at its
//     height, as after a rollback, the evaluation fails with ErrBlockChanged.
//
// A read that fails, times out or passes its limit fails the evaluation, also
// where CEL's || and && would not have needed its value.
//
// # Numbers
//
// All arithmetic is on integers (math/big): no floating point, so the result
// does not depend on the platform or the order of the rows. zScore truncates
// toward zero and saturates at the ends of an int.
//
// windowAvg is a string because a sum of wei does not fit an int. Two averages
// are compared with bigCmp. A ratio needs int(windowAvg(...)), which holds for
// gas and counts and fails (ErrEval) for a native_value average over 2^63-1
// wei, about 9.2 coins of 18 decimals. The block's own value of a metric can
// only be judged through zScore.
//
// # Limits
//
// A window is at most MaxWindowBlocks. A larger constant is refused when the
// rule is compiled, another value when it is evaluated. A window function
// costs its window size in the cost estimate, and both the estimate and the
// evaluation are bounded by costLimit. bigCmp reads strings of at most
// maxIntegerLength characters and costs by their length. No function makes a
// string or list longer than the expression holds, so the work of one step is
// bounded by the length of the expression and the number of steps by
// costLimit. A macro looks at the context as it iterates. The dearest rules
// known still run for about a second, so give Eval a context with a deadline.
//
// One evaluation reads at most MaxReads different windows; equal calls read
// once. One read takes at most 20,000 matching rows of the window and the
// block: at 1,000 blocks, more than about 20 matching transactions a block on
// average is ErrReadLimit.
package celrule
