package mcp

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Only the HTTP transport and the quota count: a process that serves stdio
// publishes no metrics. Every label value is one of this package's or of the
// constants a caller gives RefuseHTTP, never what a client sent.

// otherMethod is the method label of a message that names no served method.
const otherMethod = "other"

// The reasons of a refused HTTP request. Those of authentication are counted
// by the server that authenticates (RefuseHTTP).
const (
	RefusedOrigin     = "origin"
	RefusedURLKey     = "url_key"
	RefusedNoKey      = "no_key"
	RefusedUnknownKey = "unknown_key"
	RefusedScope      = "scope"

	refusedMethod      = "http_method"
	refusedContentType = "content_type"
	refusedAccept      = "accept"
	refusedSize        = "too_large"
	refusedBody        = "body"
	refusedMessage     = "message"
	refusedHeaders     = "headers"
	refusedVersion     = "version"
	refusedQuota       = "quota_"
)

var (
	requests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "api_mcp_requests_total",
		Help: "MCP messages answered over HTTP by method and outcome (ok, tool_error, error, accepted)",
	}, []string{"method", "outcome"})
	refusals = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "api_mcp_refusals_total",
		Help: "Refused MCP requests by reason",
	}, []string{"reason"})
)

func countRefusal(reason string) { refusals.WithLabelValues(reason).Inc() }

// countRequest counts an answered message.
func countRequest(method, outcome string) {
	switch method {
	case methodDiscover, methodInitialize, methodPing, methodToolsList, methodToolsCall,
		methodResourcesList, methodTemplatesList, methodResourcesRead, methodPromptsList, methodPromptsGet:
	default:
		method = otherMethod
	}
	requests.WithLabelValues(method, outcome).Inc()
}
