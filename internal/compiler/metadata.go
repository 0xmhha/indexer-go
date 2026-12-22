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

// metadataAppended reports whether solc appended metadata to the code of a
// contract, going by the metadata it reported for that contract. Yul has no
// metadata, and settings.metadata.appendCBOR (0.8.18 on) turns it off. The
// settings are taken from what the compiler reports, not from the request,
// because compiler releases read unusual requests differently. Metadata that
// is missing or cannot be read gives false, which asks for more of the code to
// be equal, not less.
func metadataAppended(metadata string) bool {
	var reported *struct {
		Settings *struct {
			Metadata struct {
				AppendCBOR *bool `json:"appendCBOR"`
			} `json:"metadata"`
		} `json:"settings"`
	}
	if json.Unmarshal([]byte(metadata), &reported) != nil || reported == nil || reported.Settings == nil {
		return false
	}
	appendCBOR := reported.Settings.Metadata.AppendCBOR
	return appendCBOR == nil || *appendCBOR
}

// withMetadataSelected adds the metadata output to every list of contract
// outputs in a standard json input, so that metadataAppended has something to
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
