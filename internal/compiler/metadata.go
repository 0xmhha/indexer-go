package compiler

import (
	"bytes"
	"encoding/json"
	"slices"
)

const (
	// metadataOutput is the outputSelection name of a contract's metadata.
	metadataOutput = "metadata"
	// allOutputs selects every output, metadata among them.
	allOutputs = "*"
	// fileOutputsName is the outputSelection entry of a file's own outputs,
	// which stands where contract names do.
	fileOutputsName = ""

	settingsKey        = "settings"
	outputSelectionKey = "outputSelection"
)

// compiledSettings are what a verification reads from the metadata solc
// reported for a contract.
type compiledSettings struct {
	// metadataAppended reports whether solc appended metadata to the code.
	metadataAppended bool
	// evmVersion is the EVM version solc compiled for, or empty.
	evmVersion string
}

// reportedSettings reads the metadata solc reported for a contract. Yul has no
// metadata, and settings.metadata.appendCBOR (0.8.18 on) turns the appended
// metadata off. The settings are taken from what the compiler reports, not from
// the request, because compiler releases read unusual requests differently.
// Metadata that is missing or cannot be read gives the zero value: nothing
// appended, which asks for more of the code to be equal, not less.
func reportedSettings(metadata string) compiledSettings {
	var reported *struct {
		Settings *struct {
			EVMVersion string `json:"evmVersion"`
			Metadata   struct {
				AppendCBOR *bool `json:"appendCBOR"`
			} `json:"metadata"`
		} `json:"settings"`
	}
	if json.Unmarshal([]byte(metadata), &reported) != nil || reported == nil || reported.Settings == nil {
		return compiledSettings{}
	}
	appendCBOR := reported.Settings.Metadata.AppendCBOR
	return compiledSettings{
		metadataAppended: appendCBOR == nil || *appendCBOR,
		evmVersion:       reported.Settings.EVMVersion,
	}
}

// inputEVMVersion is the EVM version a standard json input asks for, or empty.
func inputEVMVersion(input []byte) string {
	var request struct {
		Settings struct {
			EVMVersion string `json:"evmVersion"`
		} `json:"settings"`
	}
	if json.Unmarshal(input, &request) != nil {
		return ""
	}
	return request.Settings.EVMVersion
}

// withMetadataSelected adds the metadata output to every list of contract
// outputs in a standard json input, so that reportedSettings has something to
// read. It changes no code: the selection is not part of metadata or bytecode.
// Empty lists stay empty, because solc leaves such a contract uncompiled and
// compiling it could raise new errors. An input with nothing to add, or one of
// another shape, is returned as it is, for solc to judge.
func withMetadataSelected(input []byte) []byte {
	var (
		root, settings map[string]json.RawMessage
		selection      map[string]map[string][]string
	)
	if json.Unmarshal(input, &root) != nil ||
		json.Unmarshal(root[settingsKey], &settings) != nil ||
		json.Unmarshal(settings[outputSelectionKey], &selection) != nil {
		return input
	}

	added := false
	for _, contracts := range selection {
		for name, outputs := range contracts {
			if name == fileOutputsName || len(outputs) == 0 ||
				slices.Contains(outputs, metadataOutput) || slices.Contains(outputs, allOutputs) {
				continue
			}
			contracts[name] = append(outputs, metadataOutput)
			added = true
		}
	}
	if !added {
		return input
	}

	var err error
	if settings[outputSelectionKey], err = encodeUnescaped(selection); err != nil {
		return input
	}
	if root[settingsKey], err = encodeUnescaped(settings); err != nil {
		return input
	}
	output, err := encodeUnescaped(root)
	if err != nil {
		return input
	}
	return output
}

// encodeUnescaped is json.Marshal without HTML escaping, which would rewrite
// characters of sources that are passed on.
func encodeUnescaped(value any) (json.RawMessage, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
