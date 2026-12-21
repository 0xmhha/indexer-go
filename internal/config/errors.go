package config

import "strings"

// YAML keys of the settings a configuration cannot do without.
const (
	KeyRPCEndpoint  = "rpc.endpoint"
	KeyDatabasePath = "database.path"
)

// requiredSettingNames names each required setting in error messages.
var requiredSettingNames = map[string]string{
	KeyRPCEndpoint:  "RPC endpoint",
	KeyDatabasePath: "database path",
}

// MissingSettingError is returned by Validate when required settings have
// no value. It carries only their YAML keys; where a value can be given
// (a flag, an environment variable) is for the caller to say.
type MissingSettingError struct {
	Keys []string
}

// Error names each missing setting.
func (e *MissingSettingError) Error() string {
	parts := make([]string, len(e.Keys))
	for i, k := range e.Keys {
		name, ok := requiredSettingNames[k]
		if !ok {
			name = k
		}
		parts[i] = name + " is required"
	}
	return strings.Join(parts, "; ")
}

// missing returns the error of required settings without a value.
func missing(keys ...string) error { return &MissingSettingError{Keys: keys} }
