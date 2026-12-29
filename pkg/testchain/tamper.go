package testchain

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
)

// Alter rewrites the result of one JSON-RPC call. It returns the result to
// send: result itself to leave the answer as it is. It is not called for an
// answer that is an error.
type Alter func(method string, params []json.RawMessage, result json.RawMessage) json.RawMessage

// Tamper is a proxy in front of a JSON-RPC server (Server) that alters its
// answers, to act as a node that answers wrongly. It handles single calls
// and batches.
type Tamper struct {
	target string
	srv    *httptest.Server
	client *http.Client

	mu    sync.Mutex
	alter Alter
}

// NewTamper starts a proxy of the server at target. It alters nothing until
// SetAlter. Close it when done.
func NewTamper(target string) *Tamper {
	// Connections to the server are reused: a test that reads many blocks at
	// once would otherwise use up the local ports.
	transport := &http.Transport{MaxIdleConnsPerHost: 16}
	t := &Tamper{target: target, client: &http.Client{Transport: transport}}
	t.srv = httptest.NewServer(http.HandlerFunc(t.serveHTTP))
	return t
}

// URL is the RPC endpoint.
func (t *Tamper) URL() string { return t.srv.URL }

// Close stops the proxy.
func (t *Tamper) Close() {
	t.srv.Close()
	t.client.CloseIdleConnections()
}

// SetAlter sets how answers are altered; nil forwards them unchanged. Calls
// of alter do not run at the same time, so it may keep state.
func (t *Tamper) SetAlter(alter Alter) {
	t.mu.Lock()
	t.alter = alter
	t.mu.Unlock()
}

type tamperResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

func (t *Tamper) serveHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, t.target, bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := t.client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if res.StatusCode == http.StatusOK {
		if answer, err = t.rewrite(body, answer); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(answer)
}

// rewrite applies alter to the answer of the request body.
func (t *Tamper) rewrite(body, answer []byte) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.alter == nil {
		return answer, nil
	}
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || trimmed[0] != '[' {
		var req rpcRequest
		var resp tamperResponse
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(answer, &resp); err != nil {
			return nil, err
		}
		t.apply(req, &resp)
		return json.Marshal(resp)
	}
	var reqs []rpcRequest
	var resps []tamperResponse
	if err := json.Unmarshal(body, &reqs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(answer, &resps); err != nil {
		return nil, err
	}
	byID := make(map[string]rpcRequest, len(reqs))
	for _, req := range reqs {
		byID[string(req.ID)] = req
	}
	for i := range resps {
		t.apply(byID[string(resps[i].ID)], &resps[i])
	}
	return json.Marshal(resps)
}

func (t *Tamper) apply(req rpcRequest, resp *tamperResponse) {
	if len(resp.Error) == 0 {
		resp.Result = t.alter(req.Method, req.Params, resp.Result)
	}
}
