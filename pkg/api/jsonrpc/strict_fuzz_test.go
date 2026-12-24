package jsonrpc

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"go.uber.org/zap"
)

// FuzzV2Request: whatever the body, the answer is nothing (204) or JSON.
func FuzzV2Request(f *testing.F) {
	extensionsMu.Lock()
	extensions["fuzz_named"] = []Spec{{Name: "fuzz_named", Protocols: []Protocol{ProtocolV2}, ParamStructure: ParamsByName,
		Params: []ParamDescriptor{{Name: "filter", Type: ParamObject, Fields: []ParamDescriptor{optional("from", ParamString)}},
			each(optional("items", ParamArray), ParamDescriptor{Type: ParamObject,
				Fields: []ParamDescriptor{optional("name", ParamString)}})},
		NoSnapshot: true, Handler: nothing}}
	extensionsMu.Unlock()
	server := NewServer(&mockStorage{}, zap.NewNop())
	f.Cleanup(server.Close)
	extensionsMu.Lock()
	delete(extensions, "fuzz_named")
	extensionsMu.Unlock()

	for _, seed := range []string{
		``, ` `, `{`, `{}`, `[]`, `[1,{}]`, `5`, `null`, `"x"`,
		`{"jsonrpc":"2.0","id":1,"method":"rpc.discover"}`,
		`{"jsonrpc":"2.0","method":"fuzz_named","params":{"filter":{"from":"a","from":"b"},"items":[{"nam":1}]}}`,
		`[{"jsonrpc":"2.0","id":{},"method":"fuzz_named","params":[1]},{"jsonrpc":"2.0","id":"a","method":5}]`,
		"{\"jsonrpc\":\"2.0\",\"id\":\"\xff\",\"method\":\"fuzz_named\",\"params\":{\"\xff\":1}}",
		`{"jsonrpc":"2.0","id":1e999,"method":"fuzz_named","params":{"filter":1e999}}`,
	} {
		f.Add(seed)
	}
	view := server.V2()
	f.Fuzz(func(t *testing.T, body string) {
		w := serve(view, context.Background(), body)
		switch w.Code {
		case http.StatusNoContent:
			if w.Body.Len() != 0 {
				t.Fatalf("204 with a body: %q", w.Body.String())
			}
		case http.StatusOK:
			if !json.Valid(w.Body.Bytes()) {
				t.Fatalf("not JSON: %q", w.Body.String())
			}
		default:
			t.Fatalf("status %d: %q", w.Code, w.Body.String())
		}
	})
}
