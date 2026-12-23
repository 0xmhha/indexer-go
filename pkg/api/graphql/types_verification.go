package graphql

import (
	"github.com/graphql-go/graphql"
)

// Contract verification types.

// initMiscTypes initializes miscellaneous GraphQL types
func (r *TypeRegistry) initMiscTypes() {
	r.immutablePositionType = r.newObject(graphql.ObjectConfig{
		Name:        "ImmutablePosition",
		Description: "A byte range of the deployed code",
		Fields: graphql.Fields{
			"start":  &graphql.Field{Type: graphql.NewNonNull(graphql.Int)},
			"length": &graphql.Field{Type: graphql.NewNonNull(graphql.Int)},
		},
	})
	r.immutableValueType = r.newObject(graphql.ObjectConfig{
		Name:        "ImmutableValue",
		Description: "One immutable variable of a verified contract",
		Fields: graphql.Fields{
			"id": &graphql.Field{
				Type:        graphql.NewNonNull(graphql.String),
				Description: "The compiler's AST node id of the variable, library_deploy_address, or in Yul a name the source chose",
			},
			"value": &graphql.Field{
				Type:        graphql.NewNonNull(bytesType),
				Description: "The deployed bytes at each of the positions; their padding depends on the type and the compiler",
			},
			"positions": &graphql.Field{
				Type: graphql.NewNonNull(graphql.NewList(graphql.NewNonNull(r.immutablePositionType))),
			},
		},
	})

	// Contract verification type
	r.contractVerificationType = r.newObject(graphql.ObjectConfig{
		Name: "ContractVerification",
		Fields: graphql.Fields{
			"address": &graphql.Field{
				Type: graphql.NewNonNull(addressType),
			},
			"isVerified": &graphql.Field{
				Type: graphql.NewNonNull(graphql.Boolean),
			},
			"name": &graphql.Field{
				Type: graphql.String,
			},
			"compilerVersion": &graphql.Field{
				Type: graphql.String,
			},
			"optimizationEnabled": &graphql.Field{
				Type: graphql.Boolean,
			},
			"optimizationRuns": &graphql.Field{
				Type: graphql.Int,
			},
			"sourceCode": &graphql.Field{
				Type: graphql.String,
			},
			"abi": &graphql.Field{
				Type: graphql.String,
			},
			"constructorArguments": &graphql.Field{
				Type: graphql.String,
			},
			"verifiedAt": &graphql.Field{
				Type: graphql.String,
			},
			"licenseType": &graphql.Field{
				Type: graphql.String,
			},
			"matchGrade": &graphql.Field{
				Type:        graphql.String,
				Description: "What the verification rests on: exact, partial, system or unknown; null when not verified",
			},
			"immutables": &graphql.Field{
				Type: graphql.NewList(graphql.NewNonNull(r.immutableValueType)),
				Description: "Immutable variable values as read from the deployed code at verification, by first position. " +
					"The verifier does not guarantee them: deployment chooses them, and a matching source says nothing about " +
					"which value is right. A variable the runtime code never reads is not listed. Empty when the compiler " +
					"reported none; null when they were not recorded, as when its output had no immutableReferences",
				Resolve: resolveImmutables,
			},
		},
	})
}

// resolveImmutables keeps a record without values null: the library would
// serialize a nil slice as the empty list, which says there are none.
func resolveImmutables(p graphql.ResolveParams) (interface{}, error) {
	if r, ok := p.Source.(*ContractVerificationResponse); ok && r.Immutables != nil {
		return r.Immutables, nil
	}
	return nil, nil
}
