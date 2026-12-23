package schematext

import (
	"strings"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOfNamesWhatClientsRelyOn: default values, deprecations, implemented
// interfaces and union members are part of the text.
func TestOfNamesWhatClientsRelyOn(t *testing.T) {
	node := graphql.NewInterface(graphql.InterfaceConfig{Name: "Node",
		Fields:      graphql.Fields{"id": &graphql.Field{Type: graphql.String}},
		ResolveType: func(graphql.ResolveTypeParams) *graphql.Object { return nil }})
	named := graphql.NewInterface(graphql.InterfaceConfig{Name: "Named",
		Fields:      graphql.Fields{"name": &graphql.Field{Type: graphql.String}},
		ResolveType: func(graphql.ResolveTypeParams) *graphql.Object { return nil }})
	item := graphql.NewObject(graphql.ObjectConfig{Name: "Item", Interfaces: []*graphql.Interface{node, named},
		IsTypeOf: func(graphql.IsTypeOfParams) bool { return true },
		Fields: graphql.Fields{
			"id":   &graphql.Field{Type: graphql.String},
			"name": &graphql.Field{Type: graphql.String, DeprecationReason: "use id"},
		}})
	other := graphql.NewObject(graphql.ObjectConfig{Name: "Other",
		IsTypeOf: func(graphql.IsTypeOfParams) bool { return true },
		Fields:   graphql.Fields{"x": &graphql.Field{Type: graphql.Int}}})
	either := graphql.NewUnion(graphql.UnionConfig{Name: "Either", Types: []*graphql.Object{other, item},
		ResolveType: func(graphql.ResolveTypeParams) *graphql.Object { return nil }})
	filter := graphql.NewInputObject(graphql.InputObjectConfig{Name: "Filter", Fields: graphql.InputObjectConfigFieldMap{
		"size": &graphql.InputObjectFieldConfig{Type: graphql.Int, DefaultValue: 7},
		"tag":  &graphql.InputObjectFieldConfig{Type: graphql.String},
	}})
	color := graphql.NewEnum(graphql.EnumConfig{Name: "Color", Values: graphql.EnumValueConfigMap{
		"RED":  &graphql.EnumValueConfig{Value: "RED"},
		"GREY": &graphql.EnumValueConfig{Value: "GREY", DeprecationReason: `no "grey"`},
	}})
	schema, err := graphql.NewSchema(graphql.SchemaConfig{
		Types: []graphql.Type{item},
		Query: graphql.NewObject(graphql.ObjectConfig{Name: "Query", Fields: graphql.Fields{
			"items": &graphql.Field{Type: graphql.NewList(either), Args: graphql.FieldConfigArgument{
				"limit":  &graphql.ArgumentConfig{Type: graphql.Int, DefaultValue: 20},
				"all":    &graphql.ArgumentConfig{Type: graphql.Boolean, DefaultValue: false},
				"order":  &graphql.ArgumentConfig{Type: graphql.String, DefaultValue: "asc"},
				"filter": &graphql.ArgumentConfig{Type: filter},
				"color":  &graphql.ArgumentConfig{Type: color},
			}},
		}})})
	require.NoError(t, err)

	text, err := Of(schema)
	require.NoError(t, err)
	lines := strings.Split(text, "\n")
	for _, want := range []string{
		`Query.items(all: Boolean = false, color: Color, filter: Filter, limit: Int = 20, order: String = "asc"): [Either]`,
		`OBJECT Item implements Named & Node`,
		`Item.name(): String @deprecated("use id")`,
		`UNION Either = Item | Other`,
		`Filter.size: Int = 7`,
		`Filter.tag: String`,
		`Color = GREY @deprecated("no \"grey\"")`,
		`Color = RED`,
		`INTERFACE Node`,
	} {
		assert.Contains(t, lines, want)
	}
}
