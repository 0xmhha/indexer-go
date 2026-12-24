package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
)

const (
	// versionPath is served at the root and, in multichain mode, under
	// /chains/{id}.
	versionPath = "/version"

	// apiVersion and apiName are the two values /version has always
	// answered. They do not follow the build.
	apiVersion = "1.0.0"
	apiName    = "indexer-go"
)

// BuildInfo identifies the running build in GET /version. An empty value is
// left out of the answer.
type BuildInfo struct {
	Version string
	Commit  string
}

// ChainDescription is what GET /version says about one chain. A value that
// is not known is left out of the answer. JSON-RPC answers the chain id.
type ChainDescription struct {
	// Profile is the id of the chain profile.
	Profile string
	// ChainID is what eth_chainId and net_version answer; nil when it is not
	// known. GET /version does not say it.
	ChainID *uint64
	// Features returns the names of the features active on the chain,
	// sorted: an empty slice when there are none, a nil one when that is not
	// known. A nil function means it is not known either. It is called for
	// every request.
	Features func(context.Context) []string
}

// ChainDescriptions is implemented by ChainStores that can describe their
// running chains for /chains/{id}/version.
type ChainDescriptions interface {
	ChainDescription(id string) (ChainDescription, bool)
}

// versionResponse is the body of GET /version.
type versionResponse struct {
	Version                string             `json:"version"`
	Name                   string             `json:"name"`
	BuildVersion           string             `json:"buildVersion,omitempty"`
	GitCommit              string             `json:"gitCommit,omitempty"`
	ProtocolVersions       []jsonrpc.Protocol `json:"protocolVersions,omitempty"`
	DefaultProtocolVersion jsonrpc.Protocol   `json:"defaultProtocolVersion,omitempty"`
	OpenRPCVersion         string             `json:"openrpcVersion,omitempty"`
	GraphQLSchemaHash      string             `json:"graphqlSchemaHash,omitempty"`
	ChainProfile           string             `json:"chainProfile,omitempty"`
	EnabledFeatures        []string           `json:"enabledFeatures,omitzero"`
}

// versionHandler answers GET /version for the chain described by chain,
// whose GraphQL schema has the hash schemaHash. Both are zero for a server
// with no chain of its own.
func (s *Server) versionHandler(chain ChainDescription, schemaHash string) http.HandlerFunc {
	base := versionResponse{
		Version:           apiVersion,
		Name:              apiName,
		BuildVersion:      s.build.Version,
		GitCommit:         s.build.Commit,
		GraphQLSchemaHash: schemaHash,
		ChainProfile:      chain.Profile,
	}
	if s.config.EnableJSONRPC && !s.config.DeclaredOnly && !s.config.HealthOnly {
		base.ProtocolVersions = jsonrpc.Protocols()
		base.DefaultProtocolVersion = jsonrpc.DefaultProtocol
		base.OpenRPCVersion = jsonrpc.OpenRPCVersion()
	}
	return func(w http.ResponseWriter, r *http.Request) {
		response := base
		if chain.Features != nil {
			response.EnabledFeatures = chain.Features(r.Context())
		}
		w.Header().Set("Content-Type", "application/json")
		// The features change when an indexing process restarts.
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(response)
	}
}

// schemaHash is the SHA-256, in hex, of the text of the schema h serves. It
// is empty without a handler or when the schema cannot be read.
func schemaHash(h *graphql.Handler, logger *zap.Logger) string {
	if h == nil {
		return ""
	}
	text, err := h.SchemaText()
	if err != nil {
		logger.Warn("version: the GraphQL schema hash is unknown", zap.Error(err))
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
