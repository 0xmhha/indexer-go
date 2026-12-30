package ai

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
)

// MinBudget and MaxBudget bound the budget of Marshal, in encoded bytes.
const (
	MinBudget = 4 << 10
	MaxBudget = 16 << 10
)

// Ranked is one item of an answer. Items of a higher priority are kept longer.
type Ranked[T any] struct {
	Priority int
	Value    T
}

type answer struct {
	Items        []json.RawMessage `json:"items"`
	Truncated    bool              `json:"truncated"`
	DroppedItems int               `json:"dropped_items"`
}

// Marshal writes items as
//
//	{"items":[...],"truncated":false,"dropped_items":0}
//
// in at most budget bytes; a budget outside MinBudget to MaxBudget is moved to
// the nearer limit. When not all fit, whole items are dropped: first each one
// that does not fit even alone, then from the lowest priority up, the later of
// two equal priorities first. A smaller item of a lower rank is not put back.
// The kept items stay in the order given. The same input gives the same bytes.
// It fails, writing nothing, when an item cannot be encoded.
func Marshal[T any](budget int, items []Ranked[T]) ([]byte, error) {
	encoded, chosen, err := choose(budget, items)
	if err != nil {
		return nil, err
	}
	out := answer{Items: make([]json.RawMessage, 0, len(chosen)), Truncated: len(chosen) < len(items), DroppedItems: len(items) - len(chosen)}
	for _, i := range chosen {
		out.Items = append(out.Items, encoded[i])
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode answer: %w", err)
	}
	return data, nil
}

// choose returns every item encoded and the indexes, in order, of those that
// Marshal keeps within budget.
func choose[T any](budget int, items []Ranked[T]) ([]json.RawMessage, []int, error) {
	budget = min(max(budget, MinBudget), MaxBudget)
	// size is the length of an answer whose kept items and the commas between
	// them take body bytes.
	size := func(body, dropped int) (int, error) {
		frame, err := json.Marshal(answer{Items: []json.RawMessage{}, Truncated: dropped > 0, DroppedItems: dropped})
		return len(frame) + body, err
	}

	encoded := make([]json.RawMessage, len(items))
	ranked := make([]int, 0, len(items))
	for i, item := range items {
		data, err := json.Marshal(item.Value)
		if err != nil {
			return nil, nil, fmt.Errorf("encode item %d: %w", i, err)
		}
		encoded[i] = data
		alone, err := size(len(data), len(items)-1)
		if err != nil {
			return nil, nil, fmt.Errorf("encode answer: %w", err)
		}
		if alone <= budget {
			ranked = append(ranked, i)
		}
	}
	slices.SortStableFunc(ranked, func(a, b int) int { return cmp.Compare(items[b].Priority, items[a].Priority) })

	// Each further item adds more bytes than the shorter count of dropped
	// items saves, so the first that does not fit ends the answer.
	kept, body := 0, 0
	for _, i := range ranked {
		next := body + len(encoded[i])
		if kept > 0 {
			next++ // the comma
		}
		n, err := size(next, len(items)-kept-1)
		if err != nil {
			return nil, nil, fmt.Errorf("encode answer: %w", err)
		}
		if n > budget {
			break
		}
		kept, body = kept+1, next
	}

	chosen := ranked[:kept]
	slices.Sort(chosen)
	return encoded, chosen, nil
}
