package app

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// documentV2Snapshot is the OpenRPC document of JSON-RPC version 2.
const documentV2Snapshot = "testdata/api/openrpc-v2.json"

// TestV2DocumentOnlyGrows compares the version 2 document with its snapshot.
// Anything a client may rely on (a method, its access, a param, a form a param
// takes, what a described result and the shared shapes promise, an error code)
// stays; -update records additions
// and refuses the rest, which belongs in another protocol version. It does not
// write a snapshot from nothing, so a deleted one hides no break.
func TestV2DocumentOnlyGrows(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	srv := jsonrpc.NewServer(st, zap.NewNop())
	t.Cleanup(srv.Close)

	answer := httptest.NewRecorder()
	srv.V2().ServeHTTP(answer, httptest.NewRequest(http.MethodPost, "/rpc/v2",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"rpc.discover"}`)))
	var response struct {
		Result any `json:"result"`
	}
	require.NoError(t, json.Unmarshal(answer.Body.Bytes(), &response))
	got, err := json.MarshalIndent(response.Result, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')

	want, err := os.ReadFile(documentV2Snapshot)
	require.NoError(t, err, "missing snapshot; restore it from the repository")
	require.Empty(t, documentBreaks(t, want, got), "a client of version 2 would break")
	if *updateGolden {
		require.NoError(t, os.WriteFile(documentV2Snapshot, got, 0o644))
		return
	}
	require.Equal(t, string(want), string(got), "run with -update")
}

type documentParam struct {
	Name     string         `json:"name"`
	Required bool           `json:"required"`
	Schema   map[string]any `json:"schema"`
}

type documentMethod struct {
	Name           string          `json:"name"`
	ParamStructure string          `json:"paramStructure"` // absent for a method that ignores its params
	Access         string          `json:"x-access"`
	Scope          string          `json:"x-scope"`
	Params         []documentParam `json:"params"`
	Errors         []any           `json:"errors"`
	Result         struct {
		Schema map[string]any `json:"schema"`
	} `json:"result"`
}

type rpcDocument struct {
	Methods    []documentMethod `json:"methods"`
	Components struct {
		Errors map[string]struct {
			Code int `json:"code"`
		} `json:"errors"`
		Schemas map[string]any `json:"schemas"`
	} `json:"components"`
}

// documentBreaks lists what a client written against the old document can no
// longer rely on in the new one.
func documentBreaks(t *testing.T, oldRaw, newRaw []byte) []string {
	t.Helper()
	var before, after rpcDocument
	require.NoError(t, json.Unmarshal(oldRaw, &before))
	require.NoError(t, json.Unmarshal(newRaw, &after))
	var breaks []string
	for _, name := range slices.Sorted(maps.Keys(before.Components.Errors)) {
		if e, ok := after.Components.Errors[name]; !ok || e.Code != before.Components.Errors[name].Code {
			breaks = append(breaks, "error "+name)
		}
	}
	results := resultSchemas{before: before.Components.Schemas, after: after.Components.Schemas}
	for _, name := range slices.Sorted(maps.Keys(results.before)) {
		switch next, ok := results.after[name].(map[string]any); {
		case !ok:
			breaks = append(breaks, "schema "+name+" removed")
		case !results.keeps(results.before[name].(map[string]any), next):
			breaks = append(breaks, "schema "+name)
		}
	}
	for _, old := range before.Methods {
		i := slices.IndexFunc(after.Methods, func(m documentMethod) bool { return m.Name == old.Name })
		if i < 0 {
			breaks = append(breaks, old.Name+": removed")
			continue
		}
		breaks = append(breaks, methodBreaks(results, old, after.Methods[i])...)
	}
	return breaks
}

func methodBreaks(results resultSchemas, before, after documentMethod) []string {
	var breaks []string
	if before.ParamStructure != "" && after.ParamStructure != before.ParamStructure && after.ParamStructure != "either" {
		breaks = append(breaks, before.Name+": param structure")
	}
	if before.Scope != after.Scope {
		breaks = append(breaks, before.Name+": scope")
	}
	if before.Access != after.Access {
		breaks = append(breaks, before.Name+": access")
	}
	for _, old := range before.Errors {
		if !slices.ContainsFunc(after.Errors, func(e any) bool { return reflect.DeepEqual(e, old) }) {
			breaks = append(breaks, before.Name+": error removed")
		}
	}
	// A result may be described later. Once it is, a client reads by it.
	if !results.keeps(before.Result.Schema, after.Result.Schema) {
		breaks = append(breaks, before.Name+": result")
	}
	for i, old := range before.Params {
		j := slices.IndexFunc(after.Params, func(p documentParam) bool { return p.Name == old.Name })
		at := before.Name + " " + old.Name
		switch {
		case j < 0:
			breaks = append(breaks, at+": removed")
			continue
		case j != i && before.ParamStructure != "by-name":
			breaks = append(breaks, at+": position")
		case !old.Required && after.Params[j].Required:
			breaks = append(breaks, at+": required")
		}
		if !accepts(after.Params[j].Schema, old.Schema) {
			breaks = append(breaks, at+": schema")
		}
	}
	for _, p := range after.Params {
		known := slices.ContainsFunc(before.Params, func(old documentParam) bool { return old.Name == p.Name })
		if !known && p.Required {
			breaks = append(breaks, before.Name+" "+p.Name+": added as required")
		}
	}
	return breaks
}

// resultSchemas are the named shapes of the two documents whose results are
// compared.
type resultSchemas struct{ before, after map[string]any }

const schemaRefPrefix = "#/components/schemas/"

// keeps reports whether every value schema next describes is one a reader of
// schema old expects. Unlike a param, a result is what the client reads: next
// may describe more members and promise more, not less or otherwise. A $ref is
// followed; the shapes the documents share are compared by name too.
func (s resultSchemas) keeps(old, next map[string]any) bool {
	if isAnyValue(old) {
		return true
	}
	oldRef, _ := old["$ref"].(string)
	nextRef, _ := next["$ref"].(string)
	if oldRef != "" && oldRef == nextRef {
		_, ok := s.after[strings.TrimPrefix(nextRef, schemaRefPrefix)]
		return ok // the shape itself is compared by its name
	}
	if oldRef != "" || nextRef != "" {
		var ok bool
		if oldRef != "" {
			if old, ok = s.before[strings.TrimPrefix(oldRef, schemaRefPrefix)].(map[string]any); !ok {
				return false
			}
		}
		if nextRef != "" {
			if next, ok = s.after[strings.TrimPrefix(nextRef, schemaRefPrefix)].(map[string]any); !ok {
				return false
			}
		}
		return s.keeps(old, next)
	}
	for key := range mergedKeys(next, old) {
		if !s.keywordKeeps(key, old, next) {
			return false
		}
	}
	return true
}

// isAnyValue reports whether a schema says nothing about its value.
func isAnyValue(s map[string]any) bool {
	for key := range s {
		if key != "description" {
			return false
		}
	}
	return true
}

func (s resultSchemas) keywordKeeps(key string, oldSchema, nextSchema map[string]any) bool {
	old, next := oldSchema[key], nextSchema[key]
	switch key {
	case "description":
		return true
	case "anyOf":
		// The forms stay what they were: none more, such as null, none less.
		oldForms, _ := old.([]any)
		nextForms, _ := next.([]any)
		kept := func(o, n any) bool { return s.keeps(o.(map[string]any), n.(map[string]any)) }
		return len(oldForms) == len(nextForms) &&
			!slices.ContainsFunc(oldForms, func(o any) bool {
				return !slices.ContainsFunc(nextForms, func(n any) bool { return kept(o, n) })
			}) &&
			!slices.ContainsFunc(nextForms, func(n any) bool {
				return !slices.ContainsFunc(oldForms, func(o any) bool { return kept(o, n) })
			})
	}
	switch key {
	case "type", "pattern", "maximum", "maxItems", "maxLength", "minimum", "minItems", "minLength",
		"enum", "required", "properties", "items", "additionalProperties":
		if old == nil && key != "properties" {
			return true // more is said than before
		}
		if next == nil {
			return false
		}
	default: // a keyword the comparison does not know
		return reflect.DeepEqual(old, next)
	}
	switch key {
	case "maximum", "maxItems", "maxLength", "minimum", "minItems", "minLength":
		was, wasNumber := old.(float64)
		is, isNumber := next.(float64)
		if !wasNumber || !isNumber {
			return false
		}
		if strings.HasPrefix(key, "max") {
			return is <= was
		}
		return is >= was
	case "enum":
		oldValues, _ := old.([]any)
		nextValues, _ := next.([]any)
		return !slices.ContainsFunc(nextValues, func(v any) bool { return !slices.Contains(oldValues, v) })
	case "required":
		oldNames, _ := old.([]any)
		nextNames, _ := next.([]any)
		return !slices.ContainsFunc(oldNames, func(name any) bool { return !slices.Contains(nextNames, name) })
	case "properties":
		oldFields, _ := old.(map[string]any)
		nextFields, _ := next.(map[string]any)
		// A new member of a map is one of its values, also when the map had
		// named none.
		values, _ := oldSchema["additionalProperties"].(map[string]any)
		for name, field := range nextFields {
			if _, had := oldFields[name]; !had && values != nil && !s.keeps(values, field.(map[string]any)) {
				return false
			}
		}
		for name, field := range oldFields {
			kept, ok := nextFields[name].(map[string]any)
			if !ok || !s.keeps(field.(map[string]any), kept) {
				return false
			}
		}
		return true
	case "items", "additionalProperties":
		oldSchema, _ := old.(map[string]any)
		nextSchema, ok := next.(map[string]any)
		return ok && s.keeps(oldSchema, nextSchema)
	}
	return reflect.DeepEqual(old, next) // type and pattern
}

// accepts reports whether schema next takes every value schema old takes. It
// knows the keywords the documents use and calls any other difference a
// refusal.
func accepts(next, old map[string]any) bool {
	forms := func(s map[string]any) []any {
		if list, ok := s["anyOf"].([]any); ok {
			return list
		}
		return []any{s}
	}
	if next["anyOf"] != nil || old["anyOf"] != nil {
		for key := range next {
			if next["anyOf"] != nil && key != "anyOf" && key != "description" {
				return reflect.DeepEqual(next, old) // a keyword beside the forms bounds each of them
			}
		}
		for _, form := range forms(old) {
			taken := slices.ContainsFunc(forms(next), func(candidate any) bool {
				return accepts(candidate.(map[string]any), form.(map[string]any))
			})
			if !taken {
				return false
			}
		}
		return true
	}
	for key := range mergedKeys(next, old) {
		if !keywordAccepts(key, next[key], old[key]) {
			return false
		}
	}
	return true
}

func mergedKeys(a, b map[string]any) map[string]any {
	keys := maps.Clone(a)
	if keys == nil {
		keys = map[string]any{}
	}
	maps.Copy(keys, b)
	return keys
}

// keywordAccepts compares one keyword of two schemas; nil is a keyword left
// out.
func keywordAccepts(key string, next, old any) bool {
	number, isNumber := next.(float64)
	was, wasNumber := old.(float64)
	switch key {
	case "description":
		return true
	case "maximum", "maxItems", "maxLength":
		return next == nil || isNumber && wasNumber && number >= was
	case "minimum", "minItems", "minLength":
		return next == nil || isNumber && wasNumber && number <= was
	case "items":
		nextItems, _ := next.(map[string]any)
		oldItems, _ := old.(map[string]any)
		return accepts(nextItems, oldItems)
	case "properties":
		nextFields, _ := next.(map[string]any)
		oldFields, _ := old.(map[string]any)
		if old == nil && len(nextFields) > 0 {
			return false // any member was taken before
		}
		for name, field := range oldFields {
			kept, ok := nextFields[name].(map[string]any)
			if !ok || !accepts(kept, field.(map[string]any)) {
				return false
			}
		}
		return true
	case "required":
		nextNames, _ := next.([]any)
		oldNames, _ := old.([]any)
		return !slices.ContainsFunc(nextNames, func(name any) bool { return !slices.Contains(oldNames, name) })
	case "enum":
		nextValues, _ := next.([]any)
		oldValues, _ := old.([]any)
		return next == nil || old != nil && !slices.ContainsFunc(oldValues, func(v any) bool { return !slices.Contains(nextValues, v) })
	}
	return next == nil || reflect.DeepEqual(next, old)
}

func TestDocumentBreaks(t *testing.T) {
	document := func(structure, params, errors string) string {
		return `{"methods":[{"name":"m","paramStructure":"` + structure + `","params":[` + params + `]}],` +
			`"components":{"errors":{` + errors + `}}}`
	}
	const (
		a      = `{"name":"a","required":true,"schema":{"type":"string","pattern":"^0x"}}`
		b      = `{"name":"b","schema":{"type":"integer","minimum":1,"maximum":100}}`
		object = `{"name":"o","schema":{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}}`
		limit  = `"L":{"code":-32060}`
	)
	old := document("by-position", a+","+b+","+object, limit)
	for name, tc := range map[string]struct {
		next string
		want []string
	}{
		"same": {old, nil},
		"additions": {strings.Replace(document("by-position",
			a+`,{"name":"b","schema":{"anyOf":[{"type":"integer","minimum":0},{"type":"null"}]}},`+
				`{"name":"o","schema":{"type":"object","description":"d","properties":{"x":{"type":"string"},"y":{"type":"string"}}}},`+
				`{"name":"c","schema":{}}`, limit+`,"N":{"code":-32061}`),
			`{"methods":[`, `{"methods":[{"name":"n","paramStructure":"by-name","params":[]},`, 1), nil},
		"method removed":   {`{"methods":[],"components":{"errors":{` + limit + `}}}`, []string{"m: removed"}},
		"error removed":    {document("by-position", a+","+b+","+object, ""), []string{"error L"}},
		"error renumbered": {document("by-position", a+","+b+","+object, `"L":{"code":-1}`), []string{"error L"}},
		"structure":        {document("by-name", a+","+b+","+object, limit), []string{"m: param structure"}},
		"param removed":    {document("by-position", a+","+b, limit), []string{"m o: removed"}},
		"params swapped": {document("by-position", b+","+a+","+object, limit),
			[]string{"m a: position", "m b: position"}},
		"param added as required": {document("by-position", a+","+b+","+object+`,{"name":"c","required":true,"schema":{}}`, limit),
			[]string{"m c: added as required"}},
		"param made required": {document("by-position", a+`,`+strings.Replace(b, `"name":"b"`, `"name":"b","required":true`, 1)+`,`+object, limit),
			[]string{"m b: required"}},
		"access changed":   {strings.Replace(old, `"name":"m",`, `"name":"m","x-access":"mutate",`, 1), []string{"m: access"}},
		"scope added":      {strings.Replace(old, `"name":"m",`, `"name":"m","x-scope":"s",`, 1), []string{"m: scope"}},
		"either structure": {document("either", a+","+b+","+object, limit), nil},
		"bound removed":    {strings.Replace(old, `,"pattern":"^0x"`, ``, 1), nil},
		"bound beside forms": {strings.Replace(old, `{"type":"integer","minimum":1,"maximum":100}`,
			`{"maximum":1,"anyOf":[{"type":"integer"},{"type":"null"}]}`, 1), []string{"m b: schema"}},
		"type changed":    {strings.Replace(old, `"type":"integer"`, `"type":"string"`, 1), []string{"m b: schema"}},
		"pattern changed": {strings.Replace(old, `^0x`, `^0X`, 1), []string{"m a: schema"}},
		"bound narrowed":  {strings.Replace(old, `"maximum":100`, `"maximum":50`, 1), []string{"m b: schema"}},
		"bound added":     {strings.Replace(old, `"properties"`, `"maxLength":3,"properties"`, 1), []string{"m o: schema"}},
		"member removed":  {strings.Replace(old, `"x":{"type":"string"}`, ``, 1), []string{"m o: schema"}},
		"member required": {strings.Replace(old, `["x"]`, `["x","y"]`, 1), []string{"m o: schema"}},
		"form removed": {strings.Replace(old, `{"type":"integer","minimum":1,"maximum":100}`, `{"anyOf":[{"type":"string"},{"type":"null"}]}`, 1),
			[]string{"m b: schema"}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, documentBreaks(t, []byte(old), []byte(tc.next)))
		})
	}
}

// TestDocumentBreaksOfMethods: what a method without params may gain, and
// what the description of its answers may not lose.
func TestDocumentBreaksOfMethods(t *testing.T) {
	document := func(method string) []byte {
		return []byte(`{"methods":[{"name":"m",` + method + `}]}`)
	}
	const (
		described = `"params":[],"result":{"schema":{"type":"object"}}`
		failing   = `"params":[],"errors":[{"$ref":"#/components/errors/A"}]`
		open      = `"params":[{"name":"o","schema":{"type":"object"}}]`
	)
	for name, tc := range map[string]struct {
		old, next string
		want      []string
	}{
		"first optional param": {`"params":[]`, `"paramStructure":"by-name","params":[{"name":"a","schema":{}}]`, nil},
		"result described":     {`"params":[],"result":{"schema":{}}`, described, nil},
		"result retyped":       {described, `"params":[],"result":{"schema":{"type":"string"}}`, []string{"m: result"}},
		"result dropped":       {described, `"params":[]`, []string{"m: result"}},
		"error added":          {`"params":[]`, failing, nil},
		"error dropped":        {failing, `"params":[]`, []string{"m: error removed"}},
		"members bounded": {open, `"params":[{"name":"o","schema":{"type":"object","properties":{"x":{"type":"string"}}}}]`,
			[]string{"m o: schema"}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, documentBreaks(t, document(tc.old), document(tc.next)))
		})
	}
}

// TestDocumentBreaksOfResults: a described result, with the shared shapes it
// names, may gain members and narrow what it says; nothing else.
func TestDocumentBreaksOfResults(t *testing.T) {
	const (
		ref   = `{"$ref":"#/components/schemas/B"}`
		b     = `{"type":"object","properties":{"a":{"type":"string","pattern":"^0x"},"n":{"anyOf":[{"type":"string"},{"type":"null"}]},"e":{"type":"string","enum":["x","y"]},"i":{"type":"integer","minimum":1,"maximum":9},"l":{"type":"array","items":{"$ref":"#/components/schemas/T"}},"o":{"type":"object","additionalProperties":{"type":"string"}},"u":{"type":"string"}},"required":["a","n"]}`
		tee   = `{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}`
		other = `{"type":"object","properties":{}}`
	)
	document := func(result, schemas string) string {
		return `{"methods":[{"name":"m","params":[],"result":{"schema":` + result + `}}],"components":{"schemas":{` + schemas + `}}}`
	}
	shapes := `"B":` + b + `,"T":` + tee + `,"Z":` + other
	old := document(ref, shapes)
	edit := func(from, to string) string {
		next := strings.Replace(old, from, to, 1)
		if next == old {
			t.Fatalf("%q changes nothing", from)
		}
		return next
	}
	broken := []string{"schema B"}
	for name, tc := range map[string]struct {
		next string
		want []string
	}{
		"same":                {old, nil},
		"member added":        {edit(`"u":{"type":"string"}`, `"u":{"type":"string"},"w":{"type":"string"}`), nil},
		"required added":      {edit(`["a","n"]`, `["a","n","u"]`), nil},
		"described":           {edit(`"u":{"type":"string"}`, `"u":{"type":"string","description":"d"}`), nil},
		"pattern added":       {edit(`"u":{"type":"string"}`, `"u":{"type":"string","pattern":"^a"}`), nil},
		"enum narrowed":       {edit(`["x","y"]`, `["x"]`), nil},
		"bounds narrowed":     {edit(`"minimum":1,"maximum":9`, `"minimum":2,"maximum":8`), nil},
		"shape added":         {document(ref, shapes+`,"N":{}`), nil},
		"member removed":      {edit(`,"u":{"type":"string"}`, ``), broken},
		"required dropped":    {edit(`["a","n"]`, `["a"]`), broken},
		"type changed":        {edit(`"u":{"type":"string"}`, `"u":{"type":"integer"}`), broken},
		"type dropped":        {edit(`"u":{"type":"string"}`, `"u":{}`), broken},
		"made nullable":       {edit(`"u":{"type":"string"}`, `"u":{"anyOf":[{"type":"string"},{"type":"null"}]}`), broken},
		"null dropped":        {edit(`{"anyOf":[{"type":"string"},{"type":"null"}]}`, `{"type":"string"}`), broken},
		"form added":          {edit(`{"type":"null"}]`, `{"type":"null"},{"type":"boolean"}]`), broken},
		"form removed":        {edit(`,{"type":"null"}]`, `]`), broken},
		"pattern changed":     {edit(`^0x`, `^0X`), broken},
		"pattern removed":     {edit(`,"pattern":"^0x"`, ``), broken},
		"enum widened":        {edit(`["x","y"]`, `["x","y","z"]`), broken},
		"enum removed":        {edit(`,"enum":["x","y"]`, ``), broken},
		"maximum raised":      {edit(`"maximum":9`, `"maximum":10`), broken},
		"minimum removed":     {edit(`"minimum":1,`, ``), broken},
		"items removed":       {edit(`,"items":{"$ref":"#/components/schemas/T"}`, ``), broken},
		"items other shape":   {edit(`"items":{"$ref":"#/components/schemas/T"}`, `"items":{"$ref":"#/components/schemas/Z"}`), broken},
		"map member":          {edit(`"o":{"type":"object",`, `"o":{"type":"object","properties":{"k":{"type":"string"}},`), nil},
		"map member of other": {edit(`"o":{"type":"object",`, `"o":{"type":"object","properties":{"k":{"type":"integer"}},`), broken},
		"map opened":          {edit(`,"additionalProperties":{"type":"string"}`, ``), broken},
		"unknown keyword":     {edit(`"u":{"type":"string"}`, `"u":{"type":"string","format":"f"}`), broken},
		"member of a shape":   {edit(`"properties":{"x":{"type":"string"}},`, `"properties":{},`), []string{"schema T"}},
		"shape removed":       {document(ref, `"B":`+b+`,"T":`+tee), []string{"schema Z removed"}},
		"result other shape":  {document(`{"$ref":"#/components/schemas/Z"}`, shapes), []string{"m: result"}},
		"result inlined":      {document(b, shapes), nil},
		"result nullable now": {document(`{"anyOf":[`+ref+`,{"type":"null"}]}`, shapes), []string{"m: result"}},
		"result dangling":     {document(`{"$ref":"#/components/schemas/none"}`, shapes), []string{"m: result"}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, documentBreaks(t, []byte(old), []byte(tc.next)))
		})
	}
}
