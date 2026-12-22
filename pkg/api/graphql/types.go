package graphql

import (
	"github.com/graphql-go/graphql"
)

var (
	// Scalar types
	bytesType   = graphql.String
	bigIntType  = graphql.String
	addressType = graphql.String
	hashType    = graphql.String
)

func init() {
	initInputTypes()
	fillIntrospectionTypes()
}

// fillIntrospectionTypes fills graphql-go's own introspection enums, which
// every schema holds and the library would fill during the first queries. It
// fills the introspection objects itself.
func fillIntrospectionTypes() {
	for _, enum := range []*graphql.Enum{graphql.TypeKindEnumType, graphql.DirectiveLocationEnumType} {
		enum.ParseValue("")
		enum.Serialize("")
	}
}

// Every schema shares the input types, enums and PageInfo. graphql-go fills
// their field lists and value lookups on first use, so these constructors
// fill them at once: schemas built or queried at the same time then only
// read them.

// sharedInput builds an input type that every schema holds.
func sharedInput(config graphql.InputObjectConfig) *graphql.InputObject {
	input := graphql.NewInputObject(config)
	input.Fields()
	return input
}

// sharedEnum builds an enum that every schema holds.
func sharedEnum(config graphql.EnumConfig) *graphql.Enum {
	enum := graphql.NewEnum(config)
	enum.ParseValue("")
	enum.Serialize("")
	return enum
}

// sharedObject builds an object type that every schema holds.
func sharedObject(config graphql.ObjectConfig) *graphql.Object {
	object := graphql.NewObject(config)
	object.Fields()
	object.Interfaces()
	return object
}
