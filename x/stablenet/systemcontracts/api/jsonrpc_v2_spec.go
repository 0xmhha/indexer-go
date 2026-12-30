package api

import "github.com/0xmhha/indexer-go/pkg/api/jsonrpc"

// The description of the version 2 methods. A published result may gain
// members and nothing else.

const (
	paramPatternQuantity = `^0x(0|[1-9a-fA-F][0-9a-fA-F]*)$`
	paramPatternAddress  = `^0x[0-9a-fA-F]{40}$`
)

var (
	quantitySchema = stringSchema(jsonrpc.ResultPatternQuantity)
	addressSchema  = stringSchema(jsonrpc.ResultPatternAddress)
	hashSchema     = stringSchema(jsonrpc.ResultPatternHash)
)

func stringSchema(pattern string) jsonrpc.ResultSchema {
	return jsonrpc.ResultSchema{Type: jsonrpc.ResultString, Pattern: pattern}
}

func arraySchema(items jsonrpc.ResultSchema) jsonrpc.ResultSchema {
	return jsonrpc.ResultSchema{Type: jsonrpc.ResultArray, Items: &items}
}

func nullable(s jsonrpc.ResultSchema) jsonrpc.ResultSchema {
	return jsonrpc.ResultSchema{AnyOf: []jsonrpc.ResultSchema{s, {Type: jsonrpc.ResultNull}}}
}

func member(name string, s jsonrpc.ResultSchema, description string) jsonrpc.ResultMember {
	s.Description = description
	return jsonrpc.ResultMember{Name: name, Schema: s}
}

// objectSchema describes an object that always holds the members of always
// and may hold those of sometimes.
func objectSchema(always []jsonrpc.ResultMember, sometimes ...jsonrpc.ResultMember) jsonrpc.ResultSchema {
	s := jsonrpc.ResultSchema{Type: jsonrpc.ResultObject, Properties: append(append([]jsonrpc.ResultMember{}, always...), sometimes...)}
	for _, m := range always {
		s.Required = append(s.Required, m.Name)
	}
	return s
}

func listSchema(name string, item jsonrpc.ResultSchema) jsonrpc.ResultSchema {
	return objectSchema([]jsonrpc.ResultMember{
		member(name, arraySchema(item), ""),
		member("nextCursor", nullable(jsonrpc.ResultSchema{Type: jsonrpc.ResultString}),
			"the after of the next page, null on the last page"),
	})
}

func addressParam(name, description string) jsonrpc.ParamDescriptor {
	return jsonrpc.ParamDescriptor{Name: name, Type: jsonrpc.ParamAddress, Pattern: paramPatternAddress,
		Required: true, Description: description}
}

// pageParams are the after and limit of a list; what names the elements.
func pageParams(what string) []jsonrpc.ParamDescriptor {
	smallest, largest := 1, 100
	return []jsonrpc.ParamDescriptor{
		{Name: paramAfter, Type: jsonrpc.ParamString, Nullable: true,
			Description: "the nextCursor of the previous page; leave it out for the first page"},
		{Name: paramLimit, Type: jsonrpc.ParamInteger, Nullable: true, Minimum: &smallest, Maximum: &largest,
			Description: "how many " + what + " a page holds; 20 when left out"},
	}
}

// registerV2Methods adds the stablenet_* methods of version 2.
func registerV2Methods() {
	minter := objectSchema([]jsonrpc.ResultMember{
		member("minter", addressSchema, ""),
		member("configuredAllowance", quantitySchema, "what the minter was last configured with; minting does not lower it"),
	})
	proposal := objectSchema([]jsonrpc.ResultMember{
		member(paramContract, addressSchema, ""),
		member(paramProposalID, quantitySchema, ""),
		member("proposer", addressSchema, ""),
		member("actionType", hashSchema, ""),
		member("callData", stringSchema(jsonrpc.ResultPatternData), ""),
		member("memberVersion", quantitySchema, ""),
		member("requiredApprovals", quantitySchema, ""),
		member("status", jsonrpc.ResultSchema{Type: jsonrpc.ResultString, Enum: []string{
			"none", "voting", "approved", "executed", "cancelled", "expired", "failed", "rejected"}},
			"approved may also be a proposal whose execution failed: the event does not tell"),
		member("blockNumber", quantitySchema, "the block that created it"),
		member("transactionHash", hashSchema, ""),
	},
		member("timestamp", quantitySchema, "the time of the creating block in seconds"),
		member("executedBlockNumber", quantitySchema, "left out when it was not executed"),
	)
	vote := objectSchema([]jsonrpc.ResultMember{
		member("voter", addressSchema, ""),
		member("approval", jsonrpc.ResultSchema{Type: jsonrpc.ResultBoolean}, ""),
		member("blockNumber", quantitySchema, ""),
		member("transactionHash", hashSchema, ""),
	}, member("timestamp", quantitySchema, "the block time in seconds"))
	votes := objectSchema([]jsonrpc.ResultMember{
		member("votes", arraySchema(vote), "all votes, by voter address; one per voting member, at most 255"),
	})

	incomplete := jsonrpc.ErrorDescriptor{Code: jsonrpc.IndexIncomplete, Message: "index is not complete"}
	proposalParams := []jsonrpc.ParamDescriptor{
		addressParam(paramContract, "the governance contract"),
		{Name: paramProposalID, Type: jsonrpc.ParamString, Pattern: paramPatternQuantity, Required: true,
			Description: "the proposal number"},
	}
	result := func(s jsonrpc.ResultSchema) *jsonrpc.ResultSchema { return &s }

	for _, spec := range []jsonrpc.Spec{
		{
			Name: "stablenet_listActiveMinters",
			Summary: "The minters configured by events since indexing began and not removed, ordered by the " +
				"checksum (EIP-55) form of the address. Minters of the genesis state are not listed.",
			Params:  pageParams("minters"),
			Result:  result(listSchema("minters", minter)),
			Handler: listActiveMintersV2,
		},
		{
			Name:    "stablenet_getMinterAllowance",
			Summary: "A minter's configuration; null when no event since indexing began configured it, or it was removed.",
			Params:  []jsonrpc.ParamDescriptor{addressParam(paramMinter, "the minter")},
			Result:  result(nullable(minter)),
			Handler: getMinterAllowanceV2,
		},
		{
			Name: "stablenet_listBlacklistedAddresses",
			Summary: "The addresses blacklisted by events since indexing began, ordered by the checksum (EIP-55) " +
				"form of the address. Addresses blacklisted in the genesis state are not listed.",
			Params:  pageParams("addresses"),
			Result:  result(listSchema("addresses", addressSchema)),
			Handler: listBlacklistedAddressesV2,
		},
		{
			Name:    "stablenet_getProposal",
			Summary: "A governance proposal; null when no proposal of that number was created since indexing began.",
			Params:  proposalParams,
			Result:  result(nullable(proposal)),
			Handler: getProposalV2,
		},
		{
			Name: "stablenet_listProposalVotes",
			Summary: "The votes on a proposal; empty when no vote and no proposal of that number is stored. Votes of a " +
				"proposal created before indexing began are refused with the index error: the earlier ones are missing.",
			Params:  proposalParams,
			Result:  &votes,
			Handler: listProposalVotesV2,
		},
	} {
		spec.ParamStructure, spec.Access = jsonrpc.ParamsByName, jsonrpc.AccessRead
		spec.Protocols = []jsonrpc.Protocol{jsonrpc.ProtocolV2}
		spec.Errors = []jsonrpc.ErrorDescriptor{incomplete}
		jsonrpc.RegisterSpec(spec)
	}
}
