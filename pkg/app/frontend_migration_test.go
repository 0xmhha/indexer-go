package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
)

// docs/frontend/MIGRATION.md tells the frontend how to replace each document
// of known-invalid.txt. The table is Markdown that is edited by hand:
//
//   - one row per entry, between the migrationBegin and migrationEnd lines,
//     and no row naming an entry anywhere else;
//   - "Use instead" is "none" or links [id](#id) to replacements;
//   - a replacement is a "#### id" heading followed by one ```graphql block
//     and, when the document takes variables, one ```json block;
//   - a renamed or changed entry links a replacement whose operation has the
//     entry's name, so links exchanged between rows fail. A not served entry
//     has no such name to match: its replacement is another way.

const (
	migrationDocument = "../../docs/frontend/MIGRATION.md"
	migrationBegin    = "<!-- migration-table -->"
	migrationEnd      = "<!-- /migration-table -->"
	migrationHeader   = "| File | Operation | Class | Present error | Asks now | Use instead | Note |"
	migrationNone     = "none"
	migrationRemoved  = "not served"
)

var (
	migrationClasses = []string{"renamed", "changed", migrationRemoved}
	migrationHeading = regexp.MustCompile(`^#### ([a-z0-9-]+)$`)
	migrationLink    = regexp.MustCompile(`^\[([a-z0-9-]+)\]\(#([a-z0-9-]+)\)$`)
	codeSpan         = regexp.MustCompile("`([^`]+)`")
)

type migrationRow struct {
	line                  int
	key, operation, class string
	errors                []string
	replacements          []string
}

// migrationStray is a table row outside the markers.
type migrationStray struct {
	line int
	key  string
}

type migrationReplacement struct {
	line      int
	document  string
	variables string
}

// parseMigration reads the table and the replacements of the document. It
// reports every malformed part with its line.
func parseMigration(text string) (rows []migrationRow, strays []migrationStray, replacements map[string]*migrationReplacement, problems []string) {
	replacements = map[string]*migrationReplacement{}
	report := func(line int, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
	}
	var (
		inTable, sawBegin, sawEnd bool
		current                   *migrationReplacement
		fence                     string // language of the open code block
		open                      bool
		body                      []string
	)
	for i, line := range strings.Split(text, "\n") {
		number := i + 1
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if !open {
				open, fence, body = true, strings.TrimPrefix(trimmed, "```"), nil
				continue
			}
			open = false
			if current == nil {
				continue
			}
			block := strings.Join(body, "\n")
			switch {
			case fence == "graphql" && current.document == "":
				current.document = block
			case fence == "json" && current.variables == "":
				current.variables = block
			default:
				report(number, "a replacement has one graphql block and at most one json block")
			}
			continue
		}
		if open {
			body = append(body, line)
			continue
		}
		switch {
		case trimmed == migrationBegin:
			inTable, sawBegin = true, true
		case trimmed == migrationEnd:
			inTable, sawEnd = false, true
		case inTable:
			if trimmed == "" || trimmed == migrationHeader || strings.HasPrefix(trimmed, "| ---") {
				continue
			}
			row, err := parseMigrationRow(trimmed)
			if err != nil {
				report(number, "%v", err)
				continue
			}
			row.line = number
			rows = append(rows, row)
		case strings.HasPrefix(trimmed, "|"):
			if cells := strings.Split(trimmed, "|"); len(cells) > 3 {
				key := strings.Trim(strings.TrimSpace(cells[1]), "`") + " " + strings.Trim(strings.TrimSpace(cells[2]), "`")
				strays = append(strays, migrationStray{line: number, key: key})
			}
		case strings.HasPrefix(line, "#"):
			current = nil
			if m := migrationHeading.FindStringSubmatch(trimmed); m != nil {
				if replacements[m[1]] != nil {
					report(number, "replacement %q is defined twice", m[1])
					continue
				}
				current = &migrationReplacement{line: number}
				replacements[m[1]] = current
			}
		}
	}
	if !sawBegin || !sawEnd || inTable {
		problems = append(problems, fmt.Sprintf("the table is not between %s and %s", migrationBegin, migrationEnd))
	}
	return rows, strays, replacements, problems
}

func parseMigrationRow(line string) (migrationRow, error) {
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return migrationRow{}, errors.New("a table row starts and ends with |")
	}
	cells := strings.Split(line[1:len(line)-1], "|")
	if len(cells) != 7 {
		return migrationRow{}, fmt.Errorf("a table row has 7 cells, this one has %d", len(cells))
	}
	for i := range cells {
		if cells[i] = strings.TrimSpace(cells[i]); cells[i] == "" {
			return migrationRow{}, fmt.Errorf("cell %d is empty", i+1)
		}
	}
	file, operation := strings.Trim(cells[0], "`"), strings.Trim(cells[1], "`")
	row := migrationRow{key: file + " " + operation, operation: operation, class: cells[2]}
	if !slices.Contains(migrationClasses, row.class) {
		return row, fmt.Errorf("class %q is not one of %s", row.class, strings.Join(migrationClasses, ", "))
	}
	for _, m := range codeSpan.FindAllStringSubmatch(cells[3], -1) {
		row.errors = append(row.errors, m[1])
	}
	if len(row.errors) == 0 {
		return row, errors.New("the present error is not written as `code`")
	}
	if cells[5] == migrationNone {
		if row.class != migrationRemoved {
			return row, fmt.Errorf("a %s entry needs a replacement", row.class)
		}
		return row, nil
	}
	for _, link := range strings.Split(cells[5], ",") {
		m := migrationLink.FindStringSubmatch(strings.TrimSpace(link))
		if m == nil || m[1] != m[2] {
			return row, fmt.Errorf("%q is neither %s nor links of the form [id](#id)", cells[5], migrationNone)
		}
		row.replacements = append(row.replacements, m[1])
	}
	return row, nil
}

// checkMigration compares the document with the entries of known-invalid.txt
// (broken: each entry with its present errors) and validates the replacements.
func checkMigration(h *graphql.Handler, text string, broken map[string][]string) []string {
	rows, strays, replacements, problems := parseMigration(text)
	for _, stray := range strays {
		if _, known := broken[stray.key]; known {
			problems = append(problems, fmt.Sprintf("line %d: %s is in a row outside the table", stray.line, stray.key))
		}
	}
	listed := map[string]int{}
	used := map[string]bool{}
	for _, row := range rows {
		want, known := broken[row.key]
		switch {
		case !known:
			problems = append(problems, fmt.Sprintf("line %d: %s is not in known-invalid.txt", row.line, row.key))
		case listed[row.key] != 0:
			problems = append(problems, fmt.Sprintf("line %d: %s is listed twice (first at line %d)", row.line, row.key, listed[row.key]))
		case !slices.Equal(row.errors, want):
			problems = append(problems, fmt.Sprintf("line %d: %s: the present errors are %q", row.line, row.key, want))
		}
		listed[row.key] = row.line
		for _, id := range row.replacements {
			if replacements[id] == nil {
				problems = append(problems, fmt.Sprintf("line %d: there is no replacement %q", row.line, id))
			}
			used[id] = true
		}
		if row.class != migrationRemoved && !replacesOperation(row, replacements) {
			problems = append(problems, fmt.Sprintf("line %d: %s: none of its replacements is the operation %s", row.line, row.key, row.operation))
		}
	}
	for key := range broken {
		if listed[key] == 0 {
			problems = append(problems, "missing from the table: "+key)
		}
	}
	for id, r := range replacements {
		if !used[id] {
			problems = append(problems, fmt.Sprintf("line %d: no row uses replacement %q", r.line, id))
		}
		for _, p := range checkReplacement(h, r) {
			problems = append(problems, fmt.Sprintf("line %d: replacement %q: %s", r.line, id, p))
		}
	}
	slices.Sort(problems)
	return problems
}

// replacesOperation reports whether one of the row's replacements is an
// operation of the row's name. A replacement that is absent or does not parse
// is reported elsewhere and counts as fitting.
func replacesOperation(row migrationRow, replacements map[string]*migrationReplacement) bool {
	for _, id := range row.replacements {
		r := replacements[id]
		if r == nil || r.document == "" {
			return true
		}
		name, _ := documentKey(frontendDocument{Document: r.document})
		if name = strings.TrimSpace(name); name == row.operation || name == "(unparsable)" {
			return true
		}
	}
	return false
}

// checkReplacement validates a document against the served schema and its
// variables against the ones the document declares.
func checkReplacement(h *graphql.Handler, r *migrationReplacement) []string {
	doc, err := parser.Parse(parser.ParseParams{Source: r.document})
	if err != nil || r.document == "" {
		return []string{"no GraphQL document that parses"}
	}
	problems := h.Validate(r.document)
	valid := len(problems) == 0
	if _, subscription := documentKey(frontendDocument{Document: r.document}); subscription {
		problems = append(problems, frontendFailures(h, r.document, true)...)
	}
	variables := map[string]any{}
	if r.variables != "" {
		if err := json.Unmarshal([]byte(r.variables), &variables); err != nil {
			return append(problems, "the variables are not a JSON object: "+err.Error())
		}
	}
	declared := map[string]bool{}
	for _, def := range doc.Definitions {
		if op, ok := def.(*ast.OperationDefinition); ok {
			for _, v := range op.VariableDefinitions {
				declared[v.Variable.Name.Value] = true
			}
		}
	}
	for name := range variables {
		if !declared[name] {
			problems = append(problems, "the document declares no variable "+name)
		}
	}
	if !valid {
		return problems
	}
	// The library checks the values against the declared types when it runs
	// the document. The store is empty, so other errors say nothing here.
	for _, e := range h.Execute(context.Background(), r.document, variables).Errors {
		if strings.HasPrefix(e.Message, `Variable "$`) {
			problems = append(problems, e.Message)
		}
	}
	return problems
}

// brokenFrontendDocuments returns the entries of known-invalid.txt with the
// errors their documents give today, without the validator's suggestions
// (their order changes from run to run).
func brokenFrontendDocuments(t *testing.T, h *graphql.Handler) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(frontendDocuments)
	require.NoError(t, err)
	var docs []frontendDocument
	require.NoError(t, json.Unmarshal(raw, &docs))

	broken := map[string][]string{}
	for _, key := range readFrontendKnown(t) {
		broken[key] = nil
	}
	for _, d := range docs {
		key, subscription := documentKey(d)
		if _, ok := broken[key]; !ok {
			continue
		}
		for _, msg := range frontendFailures(h, d.Document, subscription) {
			msg, _, _ = strings.Cut(msg, " Did you mean")
			broken[key] = append(broken[key], msg)
		}
	}
	return broken
}

func TestFrontendMigrationTable(t *testing.T) {
	h := frontendHandler(t)
	broken := brokenFrontendDocuments(t, h)
	raw, err := os.ReadFile(migrationDocument)
	if !errors.Is(err, fs.ErrNotExist) { // a missing document lists every entry
		require.NoError(t, err)
	}
	for _, problem := range checkMigration(h, string(raw), broken) {
		t.Errorf("%s: %s", migrationDocument, problem)
	}
}

func TestCheckMigration(t *testing.T) {
	h := frontendHandler(t)
	broken := map[string][]string{
		"a.ts Old":  {`Cannot query field "old" on type "Query".`},
		"a.ts Gone": {`Cannot query field "gone" on type "Query".`},
	}
	const (
		oldRow  = "| `a.ts` | `Old` | renamed | `Cannot query field \"old\" on type \"Query\".` | x | [new](#new) | - |\n"
		goneRow = "| `a.ts` | `Gone` | not served | `Cannot query field \"gone\" on type \"Query\".` | x | none | - |\n"
		newDoc  = "#### new\n\n```graphql\nquery Old($hash: String!) { transaction(hash: $hash) { hash } }\n```\n\n```json\n{\"hash\": \"0x01\"}\n```\n"
	)
	document := func(rows, replacements string) string {
		return migrationBegin + "\n" + migrationHeader + "\n| --- |\n" + rows + migrationEnd + "\n\n" + replacements
	}
	replace := func(old, new string) string { return document(oldRow+goneRow, strings.Replace(newDoc, old, new, 1)) }

	tests := []struct {
		name string
		text string
		want []string // a part of each problem
	}{
		{name: "complete", text: document(oldRow+goneRow, newDoc)},
		{name: "missing entry", text: document(oldRow, newDoc), want: []string{"missing from the table: a.ts Gone"}},
		{
			name: "extra entry", text: document(oldRow+goneRow+strings.Replace(goneRow, "`Gone`", "`Other`", 1), newDoc),
			want: []string{"line 6: a.ts Other is not in known-invalid.txt"},
		},
		{
			name: "listed twice", text: document(oldRow+goneRow+goneRow, newDoc),
			want: []string{"line 6: a.ts Gone is listed twice (first at line 5)"},
		},
		{
			name: "missing cell", text: document(oldRow+"| `a.ts` | `Gone` |\n", newDoc),
			want: []string{"line 5: a table row has 7 cells", "missing from the table: a.ts Gone"},
		},
		{
			name: "unknown class", text: document(oldRow+strings.Replace(goneRow, "not served", "dropped", 1), newDoc),
			want: []string{`line 5: class "dropped"`, "missing from the table"},
		},
		{
			name: "renamed without replacement", text: document(strings.Replace(oldRow, "[new](#new)", "none", 1)+goneRow, ""),
			want: []string{"line 4: a renamed entry needs a replacement", "missing from the table: a.ts Old"},
		},
		{
			name: "stale error", text: document(oldRow+strings.Replace(goneRow, `"gone"`, `"went"`, 1), newDoc),
			want: []string{"line 5: a.ts Gone: the present errors are"},
		},
		{name: "no table", text: newDoc, want: []string{"the table is not between", "missing", "missing", "no row uses"}},
		{name: "unknown replacement", text: document(oldRow+goneRow, ""), want: []string{`no replacement "new"`}},
		{name: "unused replacement", text: document(oldRow+goneRow, newDoc+"\n#### spare\n\n```graphql\n{ latestHeight }\n```\n"), want: []string{`no row uses replacement "spare"`}},
		{name: "invalid document", text: replace("transaction(hash: $hash) { hash }", "transaction(hash: $hash) { nope }"), want: []string{`Cannot query field "nope"`}},
		{name: "heading without document", text: document(oldRow+goneRow, "#### new\n"), want: []string{"no GraphQL document that parses"}},
		{name: "variables are not JSON", text: replace(`{"hash": "0x01"}`, `{hash}`), want: []string{"not a JSON object"}},
		{name: "required variable absent", text: replace(`{"hash": "0x01"}`, `{}`), want: []string{`Variable "$hash" of required type "String!" was not provided.`}},
		{name: "null for a required variable", text: replace(`"0x01"`, `null`), want: []string{`Variable "$hash" of required type "String!" was not provided.`}},
		{
			name: "variable of the wrong type",
			text: document(oldRow+goneRow, strings.NewReplacer("$hash: String!", "$hash: String!, $limit: Int", "{ hash }", "{ hash } userOperations(pagination: {limit: $limit}) { totalCount }", `"0x01"}`, `"0x01", "limit": "ten"}`).Replace(newDoc)),
			want: []string{`Variable "$limit" got invalid value "ten"`},
		},
		{
			name: "known entry in a row outside the table", text: document(oldRow+goneRow, newDoc+"\n"+oldRow),
			want: []string{"line 18: a.ts Old is in a row outside the table"},
		},
		{
			name: "replacement of another entry", text: replace("query Old(", "query Other("),
			want: []string{"line 4: a.ts Old: none of its replacements is the operation Old"},
		},
		{name: "undeclared variable", text: replace(`"0x01"}`, `"0x01", "limit": 1}`), want: []string{"declares no variable limit"}},
		{
			name: "subscription the server does not serve",
			text: replace("query Old($hash: String!) { transaction(hash: $hash) { hash } }", "subscription Old($hash: String!) { nothing(hash: $hash) }"),
			want: []string{`Cannot query field "nothing"`, "no subscription the server serves"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkMigration(h, tt.text, broken)
			require.Len(t, got, len(tt.want), "%q", got)
			slices.Sort(tt.want)
			for _, want := range tt.want {
				assert.True(t, slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, want) }), "no problem with %q in %q", want, got)
			}
		})
	}
}
