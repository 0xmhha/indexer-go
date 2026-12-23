package jsonv2

import (
	"fmt"
	"slices"
	"strings"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// extensions writes what the extensions of a value add: their top level
// members, ordered by extension name, then the nested values.
func (o *object) extensions(e model.Extensions) {
	if len(e) == 0 {
		return
	}
	keys := make([]*model.ExtKey, 0, len(e))
	for k := range e {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b *model.ExtKey) int { return strings.Compare(a.String(), b.String()) })

	nested := newObject(64)
	var written []string
	for _, k := range keys {
		form := k.JSON()
		if form == nil {
			o.fail(fmt.Errorf("%w: %s", ErrNoJSONForm, k))
			return
		}
		value, err := form.Encode(e[k])
		if err != nil {
			o.fail(fmt.Errorf("jsonv2: extension %s: %w", k, err))
			return
		}
		for _, f := range value.Top {
			// Declared names were checked at registration.
			if !slices.Contains(form.Names, f.Name) || slices.Contains(written, f.Name) {
				o.fail(fmt.Errorf("%w: %s writes %q", ErrExtensionField, k, f.Name))
				return
			}
			written = append(written, f.Name)
			o.member(f.Name, f.Value)
		}
		nested.member(k.String(), value.Nested)
	}
	raw, err := nested.close()
	if err != nil {
		o.fail(err)
		return
	}
	if len(raw) > len("{}") {
		o.raw(model.ExtensionsField, raw)
	}
}
