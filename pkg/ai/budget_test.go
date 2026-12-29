package ai

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type decoded struct {
	Items        []string `json:"items"`
	Truncated    bool     `json:"truncated"`
	DroppedItems int      `json:"dropped_items"`
}

// frame is the size of an answer without items, nothing dropped.
const frame = len(`{"items":[],"truncated":false,"dropped_items":0}`)

// short keeps a failure readable: the start and the length of each item.
func short(items []string) []string {
	out := []string{}
	for _, item := range items {
		out = append(out, fmt.Sprintf("%.4s(%d)", item, len(item)))
	}
	return out
}

// text returns a string whose encoding takes n bytes.
func text(mark string, n int) string { return mark + strings.Repeat("x", n-len(mark)-2) }

func TestMarshalKeepsToTheBudget(t *testing.T) {
	// a and b together fill the smallest budget to the byte.
	a, b := text("a", 2000), text("b", MinBudget-frame-2000-1)
	over := text("b", MinBudget-frame-2000)
	big := text("big", MinBudget)
	wide := text("w", 3000)

	tests := []struct {
		name    string
		budget  int
		items   []Ranked[string]
		want    []string
		dropped int
		size    int // 0: not checked
	}{
		{name: "no items", budget: MinBudget, want: []string{}, size: frame},
		{name: "order of the input is kept", budget: MinBudget, items: []Ranked[string]{{1, "low"}, {9, "high"}}, want: []string{"low", "high"}},
		{name: "exact fit", budget: MinBudget, items: []Ranked[string]{{1, a}, {1, b}}, want: []string{a, b}, size: MinBudget},
		{name: "one item fills the budget by itself", budget: MinBudget, items: []Ranked[string]{{1, text("a", MinBudget-frame)}}, want: []string{text("a", MinBudget-frame)}, size: MinBudget},
		{name: "one item fills a cut answer", budget: MinBudget, items: []Ranked[string]{{9, text("a", MinBudget-frame+1)}, {1, "c"}}, want: []string{text("a", MinBudget-frame+1)}, dropped: 1, size: MinBudget},
		{name: "one byte over", budget: MinBudget, items: []Ranked[string]{{1, a}, {1, over}}, want: []string{a}, dropped: 1},
		{name: "the frame of a cut answer is a byte shorter", budget: MinBudget, items: []Ranked[string]{{2, a}, {2, over}, {1, "c"}}, want: []string{a, over}, dropped: 1, size: MinBudget},
		{name: "the lowest priority goes first", budget: MinBudget, items: []Ranked[string]{{1, a}, {2, over}}, want: []string{over}, dropped: 1},
		{name: "equal priorities drop the later item", budget: MinBudget, items: []Ranked[string]{{5, wide}, {5, a}, {5, "c"}}, want: []string{wide}, dropped: 2},
		{name: "nothing of lower rank is kept after a drop", budget: MinBudget, items: []Ranked[string]{{9, a}, {5, wide}, {1, "tiny"}}, want: []string{a}, dropped: 2},
		{name: "an item larger than the budget alone does not cost the others", budget: MinBudget, items: []Ranked[string]{{1, "low"}, {9, big}, {5, "mid"}}, want: []string{"low", "mid"}, dropped: 1},
		{name: "only an item larger than the budget", budget: MinBudget, items: []Ranked[string]{{1, big}}, want: []string{}, dropped: 1},
		{name: "escaped bytes count", budget: MinBudget, items: []Ranked[string]{{1, strings.Repeat("<", 700)}}, want: []string{}, dropped: 1},
		{name: "a smaller budget is raised", budget: 0, items: []Ranked[string]{{1, a}, {1, b}}, want: []string{a, b}},
		{name: "a larger budget is lowered", budget: math.MaxInt, items: []Ranked[string]{{2, text("a", 9000)}, {1, text("b", 9000)}}, want: []string{text("a", 9000)}, dropped: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Marshal(tt.budget, tt.items)
			require.NoError(t, err)
			assert.LessOrEqual(t, len(got), min(max(tt.budget, MinBudget), MaxBudget))
			if tt.size != 0 {
				assert.Len(t, got, tt.size)
			}
			var answer decoded
			require.NoError(t, json.Unmarshal(got, &answer))
			assert.Equal(t, short(tt.want), short(answer.Items))
			assert.Equal(t, tt.dropped, answer.DroppedItems)
			assert.Equal(t, tt.dropped > 0, answer.Truncated)

			again, err := Marshal(tt.budget, tt.items)
			require.NoError(t, err)
			assert.Equal(t, got, again)
		})
	}
}

// A sort that is not stable keeps the order of short inputs, so the ties here
// are many and mixed with other priorities.
func TestMarshalKeepsTheEarlierOfManyEqualPriorities(t *testing.T) {
	items := make([]Ranked[string], 100)
	for i := range items {
		items[i] = Ranked[string]{Priority: i % 3, Value: text(fmt.Sprintf("%03d", i), 200)}
	}
	got, err := Marshal(MinBudget, items)
	require.NoError(t, err)
	var answer decoded
	require.NoError(t, json.Unmarshal(got, &answer))
	require.NotEmpty(t, answer.Items)
	require.Less(t, len(answer.Items), 33, "the highest priority must not fit whole")
	want := []string{}
	for i := range answer.Items {
		want = append(want, items[3*i+2].Value)
	}
	assert.Equal(t, short(want), short(answer.Items))
}

// The count of dropped items takes more bytes as it grows; the budget holds at
// every count.
func TestMarshalManyItems(t *testing.T) {
	items := make([]Ranked[int], 10000)
	for i := range items {
		items[i] = Ranked[int]{Priority: -i, Value: 1}
	}
	for budget := MinBudget; budget < MinBudget+16; budget++ {
		got, err := Marshal(budget, items)
		require.NoError(t, err)
		require.LessOrEqual(t, len(got), budget)
		// One more item, two bytes, would not have fitted.
		require.Greater(t, len(got)+2, budget)
		var answer struct {
			Items        []int `json:"items"`
			DroppedItems int   `json:"dropped_items"`
		}
		require.NoError(t, json.Unmarshal(got, &answer))
		require.Equal(t, len(items), len(answer.Items)+answer.DroppedItems)
	}
}

func TestMarshalReportsAnItemItCannotEncode(t *testing.T) {
	got, err := Marshal(MinBudget, []Ranked[any]{{Value: "ok"}, {Value: make(chan int)}})
	var unsupported *json.UnsupportedTypeError
	assert.ErrorAs(t, err, &unsupported)
	assert.Nil(t, got)
}
