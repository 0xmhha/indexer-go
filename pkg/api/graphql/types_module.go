package graphql

import (
	"github.com/graphql-go/graphql"
)

// ERC-7579 module types.

// initModuleTypes initializes ERC-7579 Module types
func (r *TypeRegistry) initModuleTypes() {
	// InstalledModule type
	r.installedModuleType = r.newObject(graphql.ObjectConfig{
		Name:        "InstalledModule",
		Description: "A module installed on an ERC-7579 modular smart account",
		Fields: graphql.Fields{
			"account": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Smart account address",
			},
			"module": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Module contract address",
			},
			"moduleType": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "Module type (validator, executor, fallback, hook)",
			},
			"installedAt": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Block number when the module was installed",
			},
			"installedTx": &graphql.Field{
				Type:        graphql.NewNonNull(hashType),
				Description: "Transaction hash of the install event",
			},
			"active": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Boolean),
				Description: "Whether the module is currently active",
			},
			"removedAt": &graphql.Field{
				Type:        bigIntType,
				Description: "Block number when the module was removed (null if still active)",
			},
			"removedTx": &graphql.Field{
				Type:        hashType,
				Description: "Transaction hash of the uninstall event (null if still active)",
			},
			"timestamp": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Timestamp of the install event",
			},
		},
	})

	// InstalledModuleConnection for pagination
	r.installedModuleConnectionType = r.newObject(graphql.ObjectConfig{
		Name:        "InstalledModuleConnection",
		Description: "Paginated list of installed modules",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.installedModuleType))),
				Description: "List of installed modules",
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Total count of matching modules",
			},
			"pageInfo": &graphql.Field{
				Type:        graphql.NewNonNull(pageInfoType),
				Description: "Pagination information",
			},
		},
	})

	// ModuleStats type
	r.moduleStatsType = r.newObject(graphql.ObjectConfig{
		Name:        "ModuleStats",
		Description: "Aggregate statistics for a module contract",
		Fields: graphql.Fields{
			"module": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Module contract address",
			},
			"moduleType": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "Module type (validator, executor, fallback, hook)",
			},
			"totalInstalls": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Total number of installations across all accounts",
			},
			"activeInstalls": &graphql.Field{
				Type:        graphql.NewNonNull(bigIntType),
				Description: "Number of currently active installations",
			},
		},
	})

	// ModuleStatsConnection for pagination
	r.moduleStatsConnectionType = r.newObject(graphql.ObjectConfig{
		Name:        "ModuleStatsConnection",
		Description: "Paginated list of module stats",
		Fields: graphql.Fields{
			"nodes": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.moduleStatsType))),
				Description: "List of module stats",
			},
			"totalCount": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.Int),
				Description: "Total count",
			},
			"pageInfo": &graphql.Field{
				Type:        graphql.NewNonNull(pageInfoType),
				Description: "Pagination information",
			},
		},
	})

	// AccountModules type
	r.accountModulesType = r.newObject(graphql.ObjectConfig{
		Name:        "AccountModules",
		Description: "All modules installed on a smart account, grouped by type",
		Fields: graphql.Fields{
			"account": &graphql.Field{
				Type:        graphql.NewNonNull(addressType),
				Description: "Smart account address",
			},
			"validators": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.installedModuleType))),
				Description: "Validator modules",
			},
			"executors": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.installedModuleType))),
				Description: "Executor modules",
			},
			"fallbacks": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.installedModuleType))),
				Description: "Fallback modules",
			},
			"hooks": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.installedModuleType))),
				Description: "Hook modules",
			},
		},
	})
}
