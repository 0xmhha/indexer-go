package declared

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

// The words the DDL of a declared table is made of, outside quotes.
var ddlWords = []string{
	"CREATE", "TABLE", "INDEX", "ON", "NOT", "NULL", "CHECK", "CONSTRAINT", "PRIMARY", "KEY", "SELECT",
	"bigint", "bytea", "boolean", "text", "jsonb", "numeric", "octet_length", "undo_by_height_track",
}

var (
	ddlName   = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	ddlWord   = regexp.MustCompile(`^[A-Za-z_]+`)
	ddlNumber = regexp.MustCompile(`^[0-9]+`)
)

// checkDDL reads ddl token by token, apart from how it was written, and
// returns how many statements it has. Every quoted token must be a name,
// every bare word one of ddlWords; anything else, comments included, fails.
func checkDDL(ddl string) (statements int, err error) {
	depth := 0
	for rest := ddl; rest != ""; {
		switch c := rest[0]; {
		case c == ' ' || c == '\n':
			rest = rest[1:]
		case c == '"' || c == '\'':
			end := strings.IndexByte(rest[1:], c)
			if end < 0 {
				return 0, fmt.Errorf("unterminated %q", rest)
			}
			name, after := rest[1:1+end], rest[2+end:]
			// A doubled quote would continue the token.
			if !ddlName.MatchString(name) || (after != "" && after[0] == c) {
				return 0, fmt.Errorf("quoted %q", name)
			}
			rest = after
		case c == '(':
			depth, rest = depth+1, rest[1:]
		case c == ')':
			depth, rest = depth-1, rest[1:]
		case c == ',' || c == '=':
			rest = rest[1:]
		case c == ';':
			if depth != 0 {
				return 0, fmt.Errorf("statement ends inside parentheses")
			}
			statements, rest = statements+1, rest[1:]
		case ddlNumber.MatchString(rest):
			rest = rest[len(ddlNumber.FindString(rest)):]
		default:
			word := ddlWord.FindString(rest)
			if !slices.Contains(ddlWords, word) {
				return 0, fmt.Errorf("unquoted %q", rest)
			}
			rest = rest[len(word):]
		}
	}
	if depth != 0 {
		return 0, fmt.Errorf("unbalanced parentheses")
	}
	return statements, nil
}

func TestCheckDDL(t *testing.T) {
	if n, err := checkDDL("CREATE TABLE \"a\" (\"b\" text);\nSELECT undo_by_height_track('a');\n"); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	for _, bad := range []string{
		`CREATE TABLE a;`, `CREATE TABLE "a""b";`, `CREATE TABLE "a b";`, `CREATE TABLE "a`, `DROP TABLE "a";`,
		`CREATE TABLE "a"; --`, `SELECT 'a''b';`, `CREATE TABLE "a" (;`, "CREATE\tTABLE \"a\";",
	} {
		if _, err := checkDDL(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// requireSafe refuses, or gives DDL that checkDDL accepts, twice the same.
func requireSafe(t *testing.T, tp *TablePlan) {
	s, err := tp.Schema()
	if err != nil {
		return
	}
	ddl, err := s.DDL()
	if err != nil {
		t.Fatalf("a compiled schema has no DDL: %v", err)
	}
	n, err := checkDDL(ddl)
	if err != nil {
		t.Fatalf("%v in:\n%s", err, ddl)
	}
	if n != len(s.Indexes)+2 {
		t.Fatalf("%d statements for %d indexes:\n%s", n, len(s.Indexes), ddl)
	}
	seen := map[string]bool{}
	for _, c := range s.Columns {
		if seen[c.Name] {
			t.Fatalf("column %q twice:\n%s", c.Name, ddl)
		}
		seen[c.Name] = true
	}
	again, err := tp.Schema()
	if err != nil {
		t.Fatal(err)
	}
	if other, err := again.DDL(); err != nil || other != ddl {
		t.Fatalf("not deterministic: %v\n%s\n%s", err, ddl, other)
	}
}

// FuzzSchemaSignature goes the way a configuration does.
func FuzzSchemaSignature(f *testing.F) {
	f.Add(paymentSettled, "receipts", "merchant", "orderId")
	f.Add("Transfer(address indexed from, address indexed to, uint256 value)", "t", "from", "to")
	f.Add("E(string memo, bytes32 Memo, uint512 big)", "a_undo_height", "memo", "big")
	f.Add("E(uint256[] xmin)", "select", "xmin", "")
	f.Fuzz(func(t *testing.T, sig, table, key1, key2 string) {
		ev, err := ParseEvent(sig)
		if err != nil {
			return
		}
		var key []string
		for _, k := range []string{key1, key2} {
			if k != "" {
				key = append(key, k)
			}
		}
		var keys [][]string
		if len(key) > 0 {
			keys = [][]string{key}
		}
		p, err := Compile(Spec{
			Sources: []Source{{Name: "s", Address: settlement.Hex(), Events: []string{sig}}},
			Tables:  []Table{{Name: table, Source: "s", Event: ev.Name, Keys: keys}},
		})
		if err != nil {
			return
		}
		requireSafe(t, p.Tables[0])
	})
}

// FuzzSchemaNames takes any names, as an ABI file can give them.
func FuzzSchemaNames(f *testing.F) {
	f.Add("t", "a", "b", "uint256", true)
	f.Add("t", `a"`, "b') ; DROP TABLE blocks; --", "string", false)
	f.Add(`x"y`, "from", "From", "bytes32", false)
	f.Add("t", "\u212a", "k", "address[]", true)
	f.Fuzz(func(t *testing.T, table, first, second, typ string, indexed bool) {
		if len(typ) > 64 {
			return
		}
		ty, err := abi.NewType(typ, "", nil)
		if err != nil {
			return
		}
		requireSafe(t, &TablePlan{Name: table, Keys: [][]string{{first}},
			Event: abi.Event{Name: "E", Inputs: abi.Arguments{{Name: first, Type: ty, Indexed: indexed}, {Name: second, Type: ty}}}})
	})
}
