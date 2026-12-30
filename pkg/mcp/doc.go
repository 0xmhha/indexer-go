// Package mcp is the protocol core of a read-only Model Context Protocol
// server and its transports, stdio and Streamable HTTP. It holds no data and reaches no node or
// database (TestPackageReachesNoNodeStorageOrChain): what it serves comes
// through the tools, resources, resource templates and prompts a Server is
// built with.
//
// # Revisions
//
// The server speaks the revision 2026-07-28 and, for clients that are not
// there yet, 2025-11-25 and 2025-06-18. One dispatcher that knows no revision
// runs the methods; an adapter per era reads and writes the envelope (era.go).
// A request that names its revision in params._meta is of the current one.
// Any other needs the initialize handshake of its connection, or over HTTP,
// which has no connection, names its revision in MCP-Protocol-Version. There
// are no sessions beyond that and no server-sent events. Left out: subscriptions,
// logging, sampling, roots, elicitation, tasks and requests from the server.
//
// # Limits
//
// Limits bounds the size of a message and of an answer, the time of a call and
// the calls at once; a Quota bounds the calls of each principal. A tool must return when its context ends: the server does
// not abandon a call that runs.
//
// # HTTP
//
// ServeHTTPAs frames one message of a POST for a principal the caller has
// authenticated. Keys, scopes, origins and the path are the caller's
// (pkg/api).
//
// # Failures
//
// A client reads the text of a failure only if internal/publicerror allows it;
// the cause of any other is logged once and answered "internal error".
package mcp
