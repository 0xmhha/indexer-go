package jsonrpc

// Protocol names a version of the JSON-RPC protocol the server speaks, as a
// client selects it.
type Protocol string

// The protocols the server speaks. ProtocolV1 is served at the JSON-RPC path
// and at its /v1, ProtocolV2 at its /v2.
const (
	ProtocolV1 Protocol = "v1"
	ProtocolV2 Protocol = "v2"
)

// DefaultProtocol is the version of a request that names none.
const DefaultProtocol = ProtocolV1

// Protocols returns the versions the server speaks, oldest first. It is the
// one list of them: GET /version answers with it, so a version is added here
// when its path is served.
func Protocols() []Protocol { return []Protocol{ProtocolV1, ProtocolV2} }

// OpenRPCVersion is the version of the OpenRPC specification the generated
// document follows.
func OpenRPCVersion() string { return openRPCVersion }
