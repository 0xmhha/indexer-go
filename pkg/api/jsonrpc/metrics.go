package jsonrpc

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// unknownMethod is the method label of a call that names no method of its
// protocol, so that what a client sends never becomes a label.
const unknownMethod = "unknown"

var calls = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "api_jsonrpc_calls_total",
	Help: "JSON-RPC calls by protocol and method, one per item of a batch; refused calls count too",
}, []string{"protocol", "method"})

// countCall counts one call of protocol p (empty: version 1). served says
// that method is in the protocol's registry.
func countCall(p Protocol, method string, served bool) {
	if p == "" {
		p = ProtocolV1
	}
	if !served {
		method = unknownMethod
	}
	calls.WithLabelValues(string(p), method).Inc()
}
