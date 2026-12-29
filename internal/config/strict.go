package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/0xmhha/indexer-go/execwire/configfile"
)

// readFile reads a configuration file. Unlike configfile.Read, which the
// offline tools use for the files they check, it follows symbolic links: the
// operator names the file, and Kubernetes mounts a ConfigMap as links. It
// opens without blocking, so a pipe is refused instead of waited for.
func readFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // #nosec G304 -- the operator's own path
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, &inputError{"not a regular file"}
	}
	b, err := io.ReadAll(io.LimitReader(f, configfile.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	return b, nil // ParseStrictYAML checks the size
}

// DecodeStrict reads a YAML document into c. Keys Config does not name are
// refused, and so are aliases and merge keys, to keep expansion bounded and
// prevent duplicate-key ambiguity. The error names the settings and their
// lines and never repeats a value.
func DecodeStrict(b []byte, c *Config) error {
	root, err := ParseStrictYAML(b)
	if err != nil {
		return err
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(c); err != nil {
		return problemsError(findProblems(root, reflect.TypeFor[Config]()))
	}
	return nil
}

// ParseStrictYAML checks the original App document before selected operator
// placeholders can be normalized in a detached tree. Typed field validation
// remains the responsibility of DecodeStrict.
func ParseStrictYAML(b []byte) (*yaml.Node, error) {
	if len(b) > configfile.MaxBytes {
		return nil, &inputError{fmt.Sprintf("larger than %d bytes", configfile.MaxBytes)}
	}
	var root yaml.Node
	d := yaml.NewDecoder(bytes.NewReader(b))
	switch err := d.Decode(&root); {
	case errors.Is(err, io.EOF):
		return nil, &inputError{"it has no settings"}
	case err != nil:
		return nil, syntaxError(err)
	}
	var tail yaml.Node
	switch err := d.Decode(&tail); {
	case errors.Is(err, io.EOF):
	case err != nil:
		return nil, syntaxError(err)
	default:
		return nil, &inputError{"it has more than one YAML document"}
	}
	found := findProblems(&root, reflect.TypeFor[Config]())
	if slices.ContainsFunc(found, func(p problem) bool { return p.structural }) {
		return nil, problemsError(found)
	}
	return &root, nil
}
