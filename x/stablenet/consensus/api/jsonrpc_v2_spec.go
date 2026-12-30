package api

import "github.com/0xmhha/indexer-go/pkg/api/jsonrpc"

// The description of the version 2 methods. A published result may gain
// members and nothing else.

const (
	paramPatternQuantity = `^0x(0|[1-9a-fA-F][0-9a-fA-F]*)$`
	paramPatternAddress  = `^0x[0-9a-fA-F]{40}$`
	paramPatternHash     = `^0x[0-9a-fA-F]{64}$`
)

var (
	quantitySchema = stringSchema(jsonrpc.ResultPatternQuantity)
	addressSchema  = stringSchema(jsonrpc.ResultPatternAddress)
	hashSchema     = stringSchema(jsonrpc.ResultPatternHash)
	dataSchema     = stringSchema(jsonrpc.ResultPatternData)
	countSchema    = jsonrpc.ResultSchema{Type: jsonrpc.ResultInteger}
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
func objectSchema(always, sometimes []jsonrpc.ResultMember) jsonrpc.ResultSchema {
	s := jsonrpc.ResultSchema{Type: jsonrpc.ResultObject, Properties: append(append([]jsonrpc.ResultMember{}, always...), sometimes...)}
	for _, m := range always {
		s.Required = append(s.Required, m.Name)
	}
	return s
}

func param(name string, kind jsonrpc.ParamType, pattern string, required bool, description string) jsonrpc.ParamDescriptor {
	return jsonrpc.ParamDescriptor{Name: name, Type: kind, Pattern: pattern, Required: required, Nullable: !required,
		Description: description}
}

func epochSchema() jsonrpc.ResultSchema {
	return objectSchema([]jsonrpc.ResultMember{
		member("blockNumber", quantitySchema, "the epoch block; the validators sign the blocks after it up to the next one"),
		member("validators", arraySchema(objectSchema(
			[]jsonrpc.ResultMember{member("address", addressSchema, "")},
			[]jsonrpc.ResultMember{member("blsPublicKey", dataSchema, "")},
		)), "in the order of the bits of the seals"),
		member("candidates", arraySchema(objectSchema([]jsonrpc.ResultMember{
			member("address", addressSchema, ""),
			member("diligence", quantitySchema, ""),
		}, nil)), "in the order of the epoch block"),
	}, []jsonrpc.ResultMember{
		member(paramEpochNumber, quantitySchema, "left out when the index did not start at genesis"),
	})
}

func blockExtraSchema() jsonrpc.ResultSchema {
	seal := objectSchema([]jsonrpc.ResultMember{
		member("sealers", dataSchema, "a bitmap over the validators"),
		member("signature", dataSchema, ""),
	}, nil)
	return objectSchema([]jsonrpc.ResultMember{
		member("blockNumber", quantitySchema, ""),
		member("blockHash", hashSchema, ""),
		member("timestamp", quantitySchema, "the block time in seconds"),
		member("round", quantitySchema, ""),
		member("prevRound", quantitySchema, ""),
		member("randaoReveal", dataSchema, ""),
	}, []jsonrpc.ResultMember{
		member("gasTip", stringSchema(jsonrpc.ResultPatternSignedQuantity), ""),
		member("preparedSeal", seal, "of this block, as the node saw it"),
		member("committedSeal", seal, "of this block, as the node saw it"),
		member("prevPreparedSeal", seal, "of the parent block"),
		member("prevCommittedSeal", seal, "of the parent block"),
		member("epoch", epochSchema(), "on an epoch block"),
	})
}

// registerV2Methods adds the wbft_* methods of version 2.
func registerV2Methods() {
	height := func(name, description string) jsonrpc.ParamDescriptor {
		return param(name, jsonrpc.ParamString, paramPatternQuantity, true, description)
	}
	incomplete := jsonrpc.ErrorDescriptor{Code: jsonrpc.IndexIncomplete, Message: "index is not complete"}
	notFound := jsonrpc.ErrorDescriptor{Code: jsonrpc.BlockNotFound, Message: "block not found"}
	orNull := func(s jsonrpc.ResultSchema) *jsonrpc.ResultSchema {
		out := nullable(s)
		return &out
	}
	stats := objectSchema([]jsonrpc.ResultMember{
		member("validatorAddress", addressSchema, ""),
		member("fromBlock", quantitySchema, ""),
		member("toBlock", quantitySchema, ""),
		member("signingToBlock", nullable(quantitySchema),
			"the last block whose signers the counts include, null when they include none: nobody signs block 0, and "+
				"the signers of a block come with the next one"),
		member("prepareSignedCount", countSchema, "blocks of the range it prepared"),
		member("prepareMissedCount", countSchema, "blocks of the range it was a validator of and did not prepare"),
		member("commitSignedCount", countSchema, "blocks of the range it committed"),
		member("commitMissedCount", countSchema, "blocks of the range it was a validator of and did not commit"),
		member("blocksProposed", countSchema, "blocks from fromBlock to toBlock it proposed"),
	}, []jsonrpc.ResultMember{
		member("lastProposedBlock", quantitySchema, "left out when it proposed none"),
		member("lastCommittedBlock", quantitySchema, "left out when it committed none"),
	})
	signers := objectSchema([]jsonrpc.ResultMember{
		member("blockNumber", quantitySchema, ""),
		member("blockHash", hashSchema, ""),
		member("preparers", arraySchema(addressSchema), "by address; at most the validators of the epoch"),
		member("committers", arraySchema(addressSchema), "by address; at most the validators of the epoch"),
	}, nil)

	for _, spec := range []jsonrpc.Spec{
		{
			Name:    "wbft_getBlockExtra",
			Summary: "The WBFT data of a block, by number or hash; null when the block carries none that could be read.",
			Params: []jsonrpc.ParamDescriptor{
				param(paramBlockNumber, jsonrpc.ParamString, paramPatternQuantity, false, "the block; give this or blockHash"),
				param(paramBlockHash, jsonrpc.ParamHash, paramPatternHash, false, "the block hash; null when no stored block has it"),
			},
			Errors:  []jsonrpc.ErrorDescriptor{notFound, incomplete},
			Result:  orNull(blockExtraSchema()),
			Handler: getBlockExtraV2,
		},
		{
			Name:    "wbft_getEpoch",
			Summary: "An epoch, the latest when no number is given; null when there is none.",
			Params: []jsonrpc.ParamDescriptor{param(paramEpochNumber, jsonrpc.ParamString, paramPatternQuantity, false,
				"the epoch; refused with the index error when the index did not start at genesis")},
			Errors:  []jsonrpc.ErrorDescriptor{incomplete},
			Result:  orNull(epochSchema()),
			Handler: getEpochV2,
		},
		{
			Name: "wbft_getBlockSigners",
			Summary: "The validators that signed a block, as recorded from the next one; null when none are recorded, " +
				"as for block 0 and the newest block.",
			Params:  []jsonrpc.ParamDescriptor{height(paramBlockNumber, "the block")},
			Errors:  []jsonrpc.ErrorDescriptor{notFound, incomplete},
			Result:  orNull(signers),
			Handler: getBlockSignersV2,
		},
		{
			Name: "wbft_getValidatorSigningStats",
			Summary: "What a validator signed and proposed in a range of at most 10000 stored blocks. " +
				"An address that was never a validator counts nothing.",
			Params: []jsonrpc.ParamDescriptor{
				param(paramValidatorAddress, jsonrpc.ParamAddress, paramPatternAddress, true, "the validator"),
				height(paramFromBlock, "the first block of the range"),
				height(paramToBlock, "the last block of the range"),
			},
			Statistic: true,
			Errors:    []jsonrpc.ErrorDescriptor{notFound, incomplete},
			Result:    &stats,
			Handler:   getValidatorSigningStatsV2,
		},
	} {
		spec.ParamStructure, spec.Access = jsonrpc.ParamsByName, jsonrpc.AccessRead
		spec.Protocols = []jsonrpc.Protocol{jsonrpc.ProtocolV2}
		jsonrpc.RegisterSpec(spec)
	}
}
