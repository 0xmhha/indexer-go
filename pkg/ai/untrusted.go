package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxTextBytes is the most bytes of UTF-8 the value of an Untrusted holds.
const MaxTextBytes = 1 << 10

var errDecodeUntrusted = errors.New("untrusted text is not decoded from JSON")

// Untrusted is free text read from the chain, cleaned and cut (see the package
// comment). It is the only form such text takes in an answer. The zero value
// is an empty text. A value does not change and is safe to share. Do not compare
// two values with ==: it compares addresses.
type Untrusted struct {
	// value is a pointer so that fmt, where it does not call Format (an
	// unexported field of another struct, %p), prints an address and not the
	// text. Nil is the empty text.
	value     *string
	truncated bool
}

// NewUntrusted cleans s and cuts it at MaxTextBytes.
func NewUntrusted(s string) Untrusted { return newUntrusted(s, MaxTextBytes) }

// CutUntrusted is NewUntrusted cut at limit bytes, at most MaxTextBytes, for
// an answer with less room.
func CutUntrusted(s string, limit int) Untrusted {
	return newUntrusted(s, max(min(limit, MaxTextBytes), 0))
}

// newUntrusted is NewUntrusted with a limit of at most MaxTextBytes.
func newUntrusted(s string, limit int) Untrusted {
	var b strings.Builder
	invalid := false
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			if invalid {
				continue
			}
			invalid = true
		} else {
			invalid = false
			var keep bool
			if r, keep = clean(r); !keep {
				continue
			}
		}
		if b.Len()+utf8.RuneLen(r) > limit {
			return cut(b.String(), true)
		}
		b.WriteRune(r)
	}
	return cut(b.String(), false)
}

func cut(value string, truncated bool) Untrusted {
	return Untrusted{value: &value, truncated: truncated}
}

func (u Untrusted) text() string {
	if u.value == nil {
		return ""
	}
	return *u.value
}

// Format writes the length of the value and never the value, for every verb,
// so that a message or a log line does not carry the text into another string.
// Only MarshalJSON writes the text.
func (u Untrusted) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "untrusted(%d bytes)", len(u.text()))
}

// clean returns what stands for r in a value, and false when nothing does.
func clean(r rune) (rune, bool) {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', '\u0085', '\u2028', '\u2029':
		return ' ', true
	case '\u2800', // Braille pattern blank, a symbol
		'\U0001D159', // musical symbol null notehead, a symbol
		'\U00013441', // Egyptian hieroglyph full blank, a letter
		'\U00013442', // Egyptian hieroglyph half blank, a letter
		'\U00016FE4': // Khitan small script filler, a mark
		return 0, false
	}
	if unicode.Is(unicode.Zs, r) {
		return ' ', true
	}
	if !unicode.IsGraphic(r) || unicode.In(r, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
		return 0, false
	}
	return r, true
}

// MarshalJSON writes the value inside the wrapper that marks it as data.
func (u Untrusted) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Untrusted bool   `json:"untrusted_onchain_data"`
		Value     string `json:"value"`
		Truncated bool   `json:"truncated"`
	}{true, u.text(), u.truncated})
}

// UnmarshalJSON refuses: a value is made only by NewUntrusted. Without this
// method decoding an object would succeed and leave the text empty.
func (u *Untrusted) UnmarshalJSON([]byte) error { return errDecodeUntrusted }
