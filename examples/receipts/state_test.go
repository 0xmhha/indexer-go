package receipts

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// stateStore is a storage that says what its records table indexes and
// finds nothing in it.
type stateStore struct {
	port.QueryStore
	state port.FeatureState
}

func (s stateStore) FeatureStates(context.Context) (map[string]port.FeatureState, error) {
	return map[string]port.FeatureState{"records/" + Table: s.state}, nil
}

func (stateStore) SetFeatureState(context.Context, string, port.FeatureState) error { return nil }

func (stateStore) ListRecords(context.Context, string, port.Page) ([]*port.Record, string, error) {
	return nil, "", nil
}

func (stateStore) ListRecordsByKey(context.Context, string, port.RecordKey, port.Page) ([]*port.Record, string, error) {
	return nil, "", nil
}

// TestReceiptsOfRefusesOtherTables: an empty answer is given only for an
// active version 1 table with the lookup's key.
func TestReceiptsOfRefusesOtherTables(t *testing.T) {
	read := func(st port.FeatureState) error {
		_, err := receiptsOf(context.Background(), stateStore{state: st}, "0x01", "0x02")
		return err
	}
	require.NoError(t, read(port.FeatureState{Active: true, Definition: `{"keys":["merchant,orderId"]}`}))
	for name, st := range map[string]port.FeatureState{
		"off":       {Definition: `{"keys":["merchant,orderId"]}`},
		"never on":  {},
		"version 2": {Active: true, Definition: `{"keys":["merchant,orderId"],"version":2}`},
		"no key":    {Active: true, Definition: `{"keys":["device"]}`},
	} {
		assert.Error(t, read(st), name)
	}
	// Earlier blocks are still being filled: nothing found is not an answer.
	assert.Error(t, read(port.FeatureState{Active: true, Definition: `{"keys":["merchant,orderId"]}`,
		Gap: &port.BlockRange{From: 0, To: 5}}), "a gap")
}
