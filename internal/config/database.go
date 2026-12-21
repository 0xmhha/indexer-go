package config

// Database drivers (database.driver).
const (
	// DriverPebble stores the index in a Pebble database under
	// database.path (the default).
	DriverPebble = "pebble"
	// DriverPostgres stores the index in PostgreSQL (database.postgres,
	// refactoring plan R4-2).
	DriverPostgres = "postgres"
)

// DatabaseConfig holds database configuration
type DatabaseConfig struct {
	Path     string `yaml:"path"`
	ReadOnly bool   `yaml:"readonly"`
	// Driver selects the store: DriverPebble (empty) or DriverPostgres.
	Driver   string         `yaml:"driver"`
	Postgres PostgresConfig `yaml:"postgres"`
	// CacheMB is the Pebble block cache in MB; 0 uses 128. A range query
	// whose blocks do not fit reads them from the files again. In
	// multi-chain mode every chain has a cache of this size.
	CacheMB int `yaml:"cache_mb"`
}

// PostgresConfig configures the PostgreSQL store (database.driver
// postgres).
type PostgresConfig struct {
	// DSN is the connection string (postgres://user:pass@host:port/db).
	// It may hold a password; it is never logged.
	DSN string `yaml:"dsn"`
	// Schema is the PostgreSQL schema of the tables; empty uses "public".
	// In multi-chain mode each chain uses <schema>_<chain id>.
	Schema string `yaml:"schema"`
	// MaxConns caps the connection pool; 0 keeps the pgxpool default.
	MaxConns int32 `yaml:"max_conns"`
}
