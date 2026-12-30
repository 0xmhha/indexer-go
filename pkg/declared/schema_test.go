package declared

import (
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// compileTable compiles one table over one event signature.
func compileTable(t *testing.T, name, sig string, keys ...[]string) *TablePlan {
	t.Helper()
	ev, err := ParseEvent(sig)
	require.NoError(t, err)
	p, err := Compile(Spec{
		Sources: []Source{{Name: "s", Address: settlement.Hex(), Events: []string{sig}}},
		Tables:  []Table{{Name: name, Source: "s", Event: ev.Name, Keys: keys}},
	})
	require.NoError(t, err)
	return p.Tables[0]
}

// handTable is a table over arguments a signature cannot spell, as an ABI
// file can.
func handTable(t *testing.T, args ...abi.Argument) *TablePlan {
	t.Helper()
	return &TablePlan{Name: "t", Event: abi.Event{Name: "E", Inputs: args}}
}

func arg(t *testing.T, name, typ string, indexed bool, components ...abi.ArgumentMarshaling) abi.Argument {
	t.Helper()
	ty, err := abi.NewType(typ, "", components)
	require.NoError(t, err)
	return abi.Argument{Name: name, Type: ty, Indexed: indexed}
}

func TestSchemaColumnTypes(t *testing.T) {
	pair := []abi.ArgumentMarshaling{{Name: "a", Type: "uint256"}, {Name: "b", Type: "string"}}
	tests := []struct {
		typ     string
		indexed bool
		comps   []abi.ArgumentMarshaling
		want    ColumnType
		bytes   int
	}{
		{typ: "uint8", want: TypeNumeric},
		{typ: "uint64", indexed: true, want: TypeNumeric},
		{typ: "uint256", want: TypeNumeric},
		{typ: "int8", want: TypeNumeric},
		{typ: "int256", indexed: true, want: TypeNumeric},
		{typ: "address", want: TypeBytea, bytes: 20},
		{typ: "address", indexed: true, want: TypeBytea, bytes: 20},
		{typ: "bool", want: TypeBoolean},
		{typ: "bytes1", want: TypeBytea, bytes: 1},
		{typ: "bytes32", indexed: true, want: TypeBytea, bytes: 32},
		{typ: "bytes", want: TypeBytea},
		{typ: "string", want: TypeText},
		{typ: "string", indexed: true, want: TypeBytea, bytes: 32},
		{typ: "bytes", indexed: true, want: TypeBytea, bytes: 32},
		{typ: "uint256[]", want: TypeJSONB},
		{typ: "address[3]", want: TypeJSONB},
		{typ: "string[][]", want: TypeJSONB},
		{typ: "uint256[]", indexed: true, want: TypeBytea, bytes: 32},
		{typ: "tuple", comps: pair, want: TypeJSONB},
		{typ: "tuple[]", comps: pair, want: TypeJSONB},
		{typ: "tuple", comps: pair, indexed: true, want: TypeBytea, bytes: 32},
	}
	for _, tc := range tests {
		name := tc.typ
		if tc.indexed {
			name += " indexed"
		}
		t.Run(name, func(t *testing.T) {
			s, err := handTable(t, arg(t, "v", tc.typ, tc.indexed, tc.comps...)).Schema()
			require.NoError(t, err)
			got := s.Columns[len(s.Columns)-1]
			assert.Equal(t, Column{Name: "v", Argument: "v", Type: tc.want, Bytes: tc.bytes}, got)
		})
	}
}

func TestSchemaUnsupportedTypes(t *testing.T) {
	tests := []struct {
		typ     string
		indexed bool
		comps   []abi.ArgumentMarshaling
	}{
		{typ: "function"},
		{typ: "function", indexed: true},
		{typ: "function[]"},
		{typ: "uint264"},
		{typ: "uint512", indexed: true},
		{typ: "int7"},
		{typ: "uint512[2]"},
		{typ: "tuple", comps: []abi.ArgumentMarshaling{{Name: "f", Type: "function"}}},
	}
	for _, tc := range tests {
		t.Run(tc.typ, func(t *testing.T) {
			tp := handTable(t, arg(t, "weird", tc.typ, tc.indexed, tc.comps...))
			_, err := tp.Schema()
			require.Error(t, err)
			for _, part := range []string{`"t"`, "E", "weird"} {
				assert.Contains(t, err.Error(), part)
			}
		})
	}
}

// numeric(78,0) holds 78 decimal digits: every integer a contract can emit.
func TestNumericHoldsEveryInteger(t *testing.T) {
	limit := new(big.Int).Exp(big.NewInt(10), big.NewInt(78), nil)
	maxUint := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	minInt := new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 255))
	assert.Len(t, maxUint.String(), 78)
	assert.Negative(t, maxUint.Cmp(limit))
	assert.Negative(t, new(big.Int).Abs(minInt).Cmp(limit))
	assert.Equal(t, ColumnType("numeric(78,0)"), TypeNumeric)
}

func TestSchemaColumnNames(t *testing.T) {
	uintArg := func(name string) abi.Argument { return arg(t, name, "uint256", false) }
	refused := map[string][]abi.Argument{
		"block_number": {uintArg("block_number")},
		"log_index":    {uintArg("log_index")},
		"tx_hash":      {uintArg("tx_hash")},
		"address":      {uintArg("Address")},
		"block_time":   {uintArg("BLOCK_TIME")},
		"undo_height":  {uintArg("undo_height")},
		// PostgreSQL system columns, refused even when quoted.
		"tableoid": {uintArg("tableoid")},
		"xmin":     {uintArg("xMin")},
		"cmin":     {uintArg("cmin")},
		"xmax":     {uintArg("xmax")},
		"cmax":     {uintArg("cmax")},
		"ctid":     {uintArg("ctid")},
		// Two arguments, one column.
		"owner":   {uintArg("owner"), uintArg("Owner")},
		"value":   {uintArg("value"), uintArg("value")},
		"unnamed": {uintArg("")},
		// Not an identifier.
		"1x":             {uintArg("1x")},
		"a b":            {uintArg("a b")},
		`a"b`:            {uintArg(`a"b`)},
		"a$":             {uintArg("a$")},
		"\u212a":         {uintArg("\u212a")}, // lower-cases to ASCII k
		"é":              {uintArg("é")},
		"64 byte column": {uintArg(strings.Repeat("a", 64))},
		"too many":       make([]abi.Argument, maxEventArguments+1),
	}
	for i := range refused["too many"] {
		refused["too many"][i] = uintArg("a" + strings.Repeat("b", i%8) + big.NewInt(int64(i)).String())
	}
	for name, args := range refused {
		t.Run(name, func(t *testing.T) {
			_, err := handTable(t, args...).Schema()
			assert.Error(t, err)
		})
	}

	// Reserved words are usable because every name is quoted; a leading
	// underscore is common in contracts.
	s, err := handTable(t, uintArg("from"), uintArg("to"), uintArg("order"), uintArg("user"), uintArg("_tokenId"),
		uintArg(strings.Repeat("a", 63))).Schema()
	require.NoError(t, err)
	var names, args []string
	for _, c := range s.Columns[5:] {
		names, args = append(names, c.Name), append(args, c.Argument)
	}
	assert.Equal(t, []string{"from", "to", "order", "user", "_tokenid", strings.Repeat("a", 63)}, names)
	assert.Equal(t, "_tokenId", args[4])
}

func TestSchemaTableNames(t *testing.T) {
	longest := "a" + strings.Repeat("b", 41)
	s, err := compileTable(t, longest, "E(uint256 v)").Schema()
	require.NoError(t, err)
	assert.LessOrEqual(t, len(s.Name+"_undo_height"), 63)

	for _, name := range []string{longest + "c", "a_undo_height", "Upper", "a-b", `a"b`, ""} {
		tp := handTable(t, arg(t, "v", "uint256", false))
		tp.Name = name
		_, err := tp.Schema()
		assert.Error(t, err, name)
	}
}

func TestSchemaIndexes(t *testing.T) {
	const sig = "Paid(address indexed merchant, bytes32 indexed orderId, string indexed memo, uint256 amount, bool ok)"
	s, err := compileTable(t, "paid", sig, []string{"merchant", "orderId"}, []string{"memo"}, []string{"ok", "amount"}).Schema()
	require.NoError(t, err)
	assert.Equal(t, []string{"block_number", "log_index"}, s.PrimaryKey)
	assert.Equal(t, []Index{
		{Name: "dk_paid_1", Columns: []string{"merchant", "orderid", "block_number", "log_index"}},
		{Name: "dk_paid_2", Columns: []string{"memo", "block_number", "log_index"}},
		{Name: "dk_paid_3", Columns: []string{"ok", "amount", "block_number", "log_index"}},
	}, s.Indexes)

	// Values of unbounded size do not fit a B-tree entry.
	for _, sig := range []string{"E(string v)", "E(bytes v)", "E(uint256[] v)"} {
		_, err := compileTable(t, "t", sig, []string{"v"}).Schema()
		assert.ErrorContains(t, err, "v", sig)
	}
	// PostgreSQL indexes at most 32 columns.
	var args []abi.Argument
	var key []string
	for i := range 31 {
		n := "a" + big.NewInt(int64(i)).String()
		args, key = append(args, arg(t, n, "uint256", false)), append(key, n)
	}
	tp := handTable(t, args...)
	tp.Keys = [][]string{key[:30]}
	_, err = tp.Schema()
	require.NoError(t, err)
	tp.Keys = [][]string{key}
	_, err = tp.Schema()
	assert.Error(t, err)
	tp.Keys = [][]string{{"missing"}}
	_, err = tp.Schema()
	assert.Error(t, err)
}

// The text is pinned: a database keeps its checksum, so a change of it
// refuses databases that already hold the table.
func TestSchemaDDL(t *testing.T) {
	tp := compileTable(t, "receipts", paymentSettled, []string{"merchant", "orderId"})
	s, err := tp.Schema()
	require.NoError(t, err)
	got, err := s.DDL()
	require.NoError(t, err)
	assert.Equal(t, `CREATE TABLE "declared_receipts" (
    "block_number" bigint NOT NULL,
    "log_index" bigint NOT NULL,
    "tx_hash" bytea NOT NULL CHECK (octet_length("tx_hash") = 32),
    "address" bytea NOT NULL CHECK (octet_length("address") = 20),
    "block_time" bigint NOT NULL,
    "merchant" bytea NOT NULL CHECK (octet_length("merchant") = 20),
    "orderid" bytea NOT NULL CHECK (octet_length("orderid") = 32),
    "device" bytea NOT NULL CHECK (octet_length("device") = 20),
    "amount" numeric(78,0) NOT NULL,
    CONSTRAINT "dpk_receipts" PRIMARY KEY ("block_number", "log_index")
);
CREATE INDEX "dk_receipts_1" ON "declared_receipts" ("merchant", "orderid", "block_number", "log_index");
SELECT undo_by_height_track('declared_receipts');
`, got)

	// More contracts extend a table without changing its schema.
	tp.Addresses = append(tp.Addresses, merchant)
	for range 20 {
		again, err := tp.Schema()
		require.NoError(t, err)
		ddl, err := again.DDL()
		require.NoError(t, err)
		require.Equal(t, got, ddl)
	}
}

// DDL checks a schema built or changed by hand before writing it.
func TestSchemaDDLRefusesUncheckedText(t *testing.T) {
	base := func() *TableSchema {
		s, err := compileTable(t, "receipts", paymentSettled, []string{"merchant"}).Schema()
		require.NoError(t, err)
		return s
	}
	for name, change := range map[string]func(*TableSchema){
		"table":        func(s *TableSchema) { s.Name = `x"; DROP TABLE blocks; --` },
		"column":       func(s *TableSchema) { s.Columns[0].Name = `a"b` },
		"type":         func(s *TableSchema) { s.Columns[0].Type = "text); DROP TABLE blocks; --" },
		"primary key":  func(s *TableSchema) { s.PrimaryKey[0] = "a b" },
		"index":        func(s *TableSchema) { s.Indexes[0].Name = "a;b" },
		"index column": func(s *TableSchema) { s.Indexes[0].Columns[0] = "A" },
	} {
		s := base()
		change(s)
		_, err := s.DDL()
		assert.Error(t, err, name)
	}
}
