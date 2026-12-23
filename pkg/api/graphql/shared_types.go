package graphql

import (
	"github.com/graphql-go/graphql"
)

// An extension that keeps a type in a package variable shares it with every
// schema. graphql-go completes such a type on first use without a lock, so
// these constructors complete it at once: schemas built or queried at the
// same time then only read it. A type made while one schema is built does
// not need them.

// SharedObject builds a complete object type. The types of its fields must
// exist already (no thunks that name later types).
func SharedObject(config graphql.ObjectConfig) *graphql.Object { return sharedObject(config) }

// SharedInput builds a complete input type.
func SharedInput(config graphql.InputObjectConfig) *graphql.InputObject { return sharedInput(config) }

// SharedEnum builds a complete enum.
func SharedEnum(config graphql.EnumConfig) *graphql.Enum { return sharedEnum(config) }
