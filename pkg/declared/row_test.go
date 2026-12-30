package declared

import (
	"encoding/json"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// TestTableSchemaDDLIsPinned: a database records the checksum of this text,
// so changing what the same declaration produces locks existing databases
// out of their tables. A change of it needs a migration of its own.
func TestTableSchemaDDLIsPinned(t *testing.T) {
	plan, err := Compile(Spec{
		Sources: []Source{{Name: "s", Address: "0x0000000000000000000000000000000000000001", Events: []string{
			"E(address indexed who, uint256 amount, int8 delta, bool ok, bytes32 id, bytes data, string note, uint8[] tags, string indexed label)"}}},
		Tables: []Table{{Name: "items", Source: "s", Event: "E", Keys: [][]string{{"who", "amount"}, {"id"}}}},
	})
	require.NoError(t, err)
	schema, err := plan.Tables[0].Schema()
	require.NoError(t, err)
	ddl, err := schema.DDL()
	require.NoError(t, err)
	assert.Equal(t, `CREATE TABLE "declared_items" (
    "block_number" bigint NOT NULL,
    "log_index" bigint NOT NULL,
    "tx_hash" bytea NOT NULL CHECK (octet_length("tx_hash") = 32),
    "address" bytea NOT NULL CHECK (octet_length("address") = 20),
    "block_time" bigint NOT NULL,
    "who" bytea NOT NULL CHECK (octet_length("who") = 20),
    "amount" numeric(78,0) NOT NULL,
    "delta" numeric(78,0) NOT NULL,
    "ok" boolean NOT NULL,
    "id" bytea NOT NULL CHECK (octet_length("id") = 32),
    "data" bytea NOT NULL,
    "note" text NOT NULL,
    "tags" jsonb NOT NULL,
    "label" bytea NOT NULL CHECK (octet_length("label") = 32),
    CONSTRAINT "dpk_items" PRIMARY KEY ("block_number", "log_index")
);
CREATE INDEX "dk_items_1" ON "declared_items" ("who", "amount", "block_number", "log_index");
CREATE INDEX "dk_items_2" ON "declared_items" ("id", "block_number", "log_index");
SELECT undo_by_height_track('declared_items');
`, ddl)
}

// TestTypedDefinitionChanges: version 1 definitions keep their text; a
// version 2 one is replaced, extended or incompatible.
func TestTypedDefinitionChanges(t *testing.T) {
	v1 := TableDefinition{Event: "E", Addresses: []string{"a"}, Keys: []string{"k"}}
	v2 := v1
	v2.Version, v2.MaxBytes, v2.MaxElements = 2, 10, 10
	text := func(d TableDefinition) string {
		data, err := json.Marshal(d)
		require.NoError(t, err)
		return string(data)
	}
	assert.Equal(t, `{"event":"E","addresses":["a"],"keys":["k"]}`, text(v1))
	with := func(d TableDefinition, change func(*TableDefinition)) TableDefinition {
		d.Addresses = append([]string{}, d.Addresses...)
		change(&d)
		return d
	}
	for name, c := range map[string]struct {
		stored string
		cur    TableDefinition
		want   DefinitionChange
	}{
		"same":                 {text(v2), v2, DefinitionUnchanged},
		"to version 2":         {text(v1), v2, DefinitionReplaced},
		"hash to version 2":    {v1.legacyDefinition(), v2, DefinitionReplaced},
		"back to version 1":    {text(v2), v1, DefinitionIncompatible},
		"more contracts":       {text(v2), with(v2, func(d *TableDefinition) { d.Addresses = append(d.Addresses, "b") }), DefinitionExtended},
		"a contract less":      {text(with(v2, func(d *TableDefinition) { d.Addresses = append(d.Addresses, "b") })), v2, DefinitionIncompatible},
		"larger limit":         {text(v2), with(v2, func(d *TableDefinition) { d.MaxBytes = 11 }), DefinitionExtended},
		"smaller limit":        {text(v2), with(v2, func(d *TableDefinition) { d.MaxElements = 9 }), DefinitionIncompatible},
		"one up, one down":     {text(v2), with(v2, func(d *TableDefinition) { d.MaxBytes, d.MaxElements = 11, 9 }), DefinitionIncompatible},
		"version 2, other key": {text(v1), with(v2, func(d *TableDefinition) { d.Keys = []string{"j"} }), DefinitionIncompatible},
	} {
		assert.Equal(t, c.want, CompareDefinitions(c.stored, c.cur), name)
	}
}

// TestRowOfAnIndexedTuple: an indexed value of any size is its topic, and a
// bytes value over the limit is refused.
func TestRowOfAnIndexedTuple(t *testing.T) {
	pair := []abi.ArgumentMarshaling{{Name: "a", Type: "uint256"}, {Name: "b", Type: "string"}}
	table := handTable(t, arg(t, "pair", "tuple", true, pair...), arg(t, "data", "bytes", false))
	schema, err := table.Schema()
	require.NoError(t, err)
	data, err := abi.Arguments{arg(t, "data", "bytes", false)}.Pack([]byte{1, 2, 3})
	require.NoError(t, err)
	topic := common.Hash{7}
	l := &model.Log{Topics: []common.Hash{{1}, topic}, Data: data}

	row, err := table.Row(schema, l, Limits{Bytes: 3})
	require.NoError(t, err)
	assert.Equal(t, []any{topic.Bytes(), []byte{1, 2, 3}}, row)
	_, err = table.Row(schema, l, Limits{Bytes: 2})
	assert.ErrorIs(t, err, RefusedBytes)
}
