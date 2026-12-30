package notifications

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/declared"

	"github.com/0xmhha/indexer-go/internal/lru"
)

// A filter's Event names one event by its human-readable signature with
// argument names ("Swap(address indexed sender, int256 amount0, ...)"): a
// log matches only when its first topic is that event's, and the
// notification carries the decoded arguments (EventPayload.Decoded).
// Participants match logs where one of the addresses is an indexed
// argument (topics after the first), such as the from or to of a token
// Transfer.

// filterEvents caches the compiled event signatures used last, for every
// service of the process. It has room for all the settings one service
// loads, so matching a block's logs does not compile again; signatures that
// requests only check do not accumulate.
var filterEvents = newFilterEvents()

func newFilterEvents() *lru.Cache[string, *declared.TablePlan] {
	c, err := lru.New[string, *declared.TablePlan](maxLoadedSettings)
	if err != nil {
		panic(err) // the capacity is a positive constant
	}
	return c
}

// filterEvent returns the compiled event of a signature.
func filterEvent(sig string) (*declared.TablePlan, error) {
	if p, ok := filterEvents.Get(sig); ok {
		return p, nil
	}
	ev, err := declared.ParseEvent(sig)
	if err != nil {
		return nil, err
	}
	if ev.Anonymous {
		return nil, fmt.Errorf("event %s is anonymous", ev.Name)
	}
	for _, a := range ev.Inputs {
		if a.Name == "" {
			return nil, fmt.Errorf("event %s has an unnamed argument", ev.Name)
		}
	}
	p := &declared.TablePlan{Name: ev.Name, Event: ev}
	filterEvents.Add(sig, p)
	return p, nil
}

// validateFilter checks a setting's filter when it is registered.
func validateFilter(f *NotifyFilter) error {
	if f == nil || f.Event == "" {
		return nil
	}
	if _, err := filterEvent(f.Event); err != nil {
		return fmt.Errorf("filter event %q: %w", f.Event, err)
	}
	return nil
}

// matchesEvent reports whether a log (by its topics) is of the filter's
// event: its first topic is the event's and it has one topic per indexed
// argument after it. Events of the same signature with other indexed
// arguments share the first topic (an ERC-721 Transfer indexes the token
// id an ERC-20 Transfer has in its data) but are not the filter's event.
func matchesEvent(f *NotifyFilter, topics []common.Hash) bool {
	if f.Event == "" {
		return true
	}
	p, err := filterEvent(f.Event)
	if err != nil || len(topics) == 0 || topics[0] != p.Event.ID {
		return false
	}
	indexed := 0
	for _, a := range p.Event.Inputs {
		if a.Indexed {
			indexed++
		}
	}
	return len(topics) == indexed+1
}

// matchesParticipants reports whether one of the filter's participants is
// an indexed argument of the log.
func matchesParticipants(f *NotifyFilter, topics []common.Hash) bool {
	if len(f.Participants) == 0 {
		return true
	}
	for _, topic := range topics[min(1, len(topics)):] {
		for _, a := range f.Participants {
			if topic == common.BytesToHash(a.Bytes()) {
				return true
			}
		}
	}
	return false
}

// decodeFilterEvent returns the arguments of a log of the filter's event,
// nil when the filter names no event or the log does not decode.
func decodeFilterEvent(f *NotifyFilter, l *types.Log) map[string]string {
	if f == nil || f.Event == "" || l == nil {
		return nil
	}
	p, err := filterEvent(f.Event)
	if err != nil {
		return nil
	}
	fields, err := p.Decode(gethconv.LogFromGeth(l))
	if err != nil {
		return nil
	}
	return fields
}

// FilterInput is a filter as an API request gives it, every value as a
// string.
type FilterInput struct {
	Addresses    []string   `json:"addresses,omitempty"`
	Topics       [][]string `json:"topics,omitempty"`
	MinValue     *string    `json:"minValue,omitempty"`
	Event        string     `json:"event,omitempty"`
	Participants []string   `json:"participants,omitempty"`
}

// Parse returns the filter, refusing malformed addresses, topics and
// event signatures instead of dropping them.
func (in FilterInput) Parse() (*NotifyFilter, error) {
	f := &NotifyFilter{Event: in.Event}
	address := func(field, s string) (common.Address, error) {
		if !common.IsHexAddress(s) {
			return common.Address{}, fmt.Errorf("filter %s: %q is not an address", field, s)
		}
		return common.HexToAddress(s), nil
	}
	for _, s := range in.Addresses {
		a, err := address("addresses", s)
		if err != nil {
			return nil, err
		}
		f.Addresses = append(f.Addresses, a)
	}
	for _, s := range in.Participants {
		a, err := address("participants", s)
		if err != nil {
			return nil, err
		}
		f.Participants = append(f.Participants, a)
	}
	for i, options := range in.Topics {
		position := []common.Hash{}
		for _, s := range options {
			b, err := hexutil.Decode(s)
			if err != nil || len(b) != common.HashLength {
				return nil, fmt.Errorf("filter topics[%d]: %q is not a 32-byte hex value", i, s)
			}
			position = append(position, common.BytesToHash(b))
		}
		f.Topics = append(f.Topics, position)
	}
	if in.MinValue != nil && *in.MinValue != "" {
		v := *in.MinValue
		f.MinValue = &v
	}
	if err := validateFilter(f); err != nil {
		return nil, err
	}
	return f, nil
}
