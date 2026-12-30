package notifications

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Compiled events are kept for the signatures used last, not for every
// signature a request ever named.
func TestCompiledFilterEventsAreBounded(t *testing.T) {
	const first = "Bounded0(uint256 value)"
	p, err := filterEvent(first)
	require.NoError(t, err)
	again, err := filterEvent(first)
	require.NoError(t, err)
	assert.Same(t, p, again, "a signature in use is compiled once")

	compile := func(from, to int) {
		for i := from; i < to; i++ {
			_, err := filterEvent(fmt.Sprintf("Bounded%d(uint256 value)", i))
			require.NoError(t, err)
		}
	}
	compile(1, 10000)
	kept, err := filterEvent(first)
	require.NoError(t, err)
	assert.Same(t, p, kept, "10000 signatures fit")
	compile(10000, 20000)
	evicted, err := filterEvent(first)
	require.NoError(t, err)
	assert.NotSame(t, p, evicted, "the signature used longest ago is dropped")
}
