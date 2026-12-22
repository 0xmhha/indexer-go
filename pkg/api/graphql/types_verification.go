package graphql

import (
	"github.com/graphql-go/graphql"
)

// Contract verification types.
var (
	// Contract verification types
	contractVerificationType *graphql.Object
)

// initMiscTypes initializes miscellaneous GraphQL types
func initMiscTypes() {
	// Contract verification type
	contractVerificationType = graphql.NewObject(graphql.ObjectConfig{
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
		},
	})
}
