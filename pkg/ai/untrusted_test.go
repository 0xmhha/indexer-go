package ai

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewUntrustedCleans(t *testing.T) {
	tests := []struct {
		name, in, want string
		truncated      bool
	}{
		{name: "empty"},
		{name: "plain text is kept", in: "Wrapped Ether (WETH) 1.0", want: "Wrapped Ether (WETH) 1.0"},
		{name: "letters marks and symbols are kept", in: "caf\u0065\u0301 \ud55c\uae00 \u20ac \U0001F600\u00a0x", want: "caf\u0065\u0301 \ud55c\uae00 \u20ac \U0001F600 x"},
		{name: "C0 and DEL", in: "\x00a\x01b\x1bc\x7fd", want: "abcd"},
		{name: "C1", in: "a\u0080b\u009fc", want: "abc"},
		{name: "line breaks and tabs become spaces", in: "a\nb\tc\r\nd\ve\ff\u0085g\u2028h\u2029i", want: "a b c  d e f g h i"},
		{name: "every space becomes an ordinary one", in: "a\u00a0b\u1680c\u2000d\u2009e\u200af\u202fg\u205fh\u3000i", want: "a b c d e f g h i"},
		{name: "blank characters that are letters symbols or marks", in: "a\u2800b\U0001D159c\U00013441d\U00013442e\U00016FE4f", want: "abcdef"},
		{name: "bidirectional controls", in: "a\u061cb\u200ec\u200fd\u202ae\u202ef\u2066g\u2069h", want: "abcdefgh"},
		{name: "zero width and invisible operators", in: "a\u200bb\u200cc\u200dd\u2060e\u2064f\ufeffg\u00adh\u180ei", want: "abcdefghi"},
		{name: "tag characters", in: "a\U000E0001\U000E0041\U000E007Fb\U000E0000\U000E001Fc", want: "abc"},
		{name: "invisible characters outside the format category", in: "a\u034fb\u115fc\u1160d\u3164e\uffa0f\ufe0fg\U000E0100h\u2065i\u17b4j\u180bk", want: "abcdefghijk"},
		{name: "private use unassigned and noncharacters", in: "a\ue000b\U000F0000c\u0378d\ufffee\U0010FFFFf", want: "abcdef"},
		{name: "a run of invalid bytes becomes one mark", in: "a\xff\xfe\xfdb\xed\xa0\x80c\xc3", want: "a\ufffdb\ufffdc\ufffd"},
		{name: "exactly the limit", in: strings.Repeat("a", MaxTextBytes), want: strings.Repeat("a", MaxTextBytes)},
		{name: "one byte over", in: strings.Repeat("a", MaxTextBytes+1), want: strings.Repeat("a", MaxTextBytes), truncated: true},
		{name: "2 KiB", in: strings.Repeat("a", 2048), want: strings.Repeat("a", MaxTextBytes), truncated: true},
		{name: "a rune is not split", in: strings.Repeat("a", MaxTextBytes-2) + "\ud55cb", want: strings.Repeat("a", MaxTextBytes-2), truncated: true},
		{name: "removed characters do not count against the limit", in: strings.Repeat("\u200b", 2048) + strings.Repeat("a", MaxTextBytes) + "\u200b\x00", want: strings.Repeat("a", MaxTextBytes)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NewUntrusted(tt.in)
			assert.Equal(t, tt.want, got.text())
			assert.Equal(t, tt.truncated, got.truncated)
		})
	}
}

// Every code point alone: what survives is in none of the removed classes.
func TestNewUntrustedOverAllCodePoints(t *testing.T) {
	removed := []*unicode.RangeTable{
		unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Cn, unicode.Zl, unicode.Zp,
		unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point,
	}
	var bad []string
	for r := rune(0); r <= unicode.MaxRune; r++ {
		for _, got := range NewUntrusted(string(r)).text() {
			if unicode.In(got, removed...) || unicode.Is(unicode.Zs, got) && got != ' ' ||
				strings.ContainsRune("\u2800\U0001D159\U00013441\U00013442\U00016FE4", got) {
				bad = append(bad, fmt.Sprintf("%U gives %U", r, got))
			}
		}
	}
	assert.Empty(t, bad)
}

// Neither fmt nor a log line carries the text into another string.
func TestUntrustedPrintsNoText(t *testing.T) {
	const secret = "Zq7xMarker"
	u := NewUntrusted(secret)
	type exported struct{ Name Untrusted }
	type unexported struct{ name Untrusted }
	values := map[string]any{
		"value": u, "pointer": &u, "slice": []Untrusted{u},
		"struct": exported{u}, "struct pointer": &exported{u},
		"unexported field": unexported{u}, "pointer to unexported field": &unexported{u},
	}
	// Not constants, so that vet lets the wrong verbs through.
	formats := []string{"%v", "%s", "%q", "%+v", "%#v", "%x", "%X", "%d", "%p", "%w", "%10.3v"}
	leaks := []string{secret, fmt.Sprintf("%x", secret), fmt.Sprintf("%X", secret), "90 113 55", "0x5a, 0x71"}
	for name, v := range values {
		var logged bytes.Buffer
		slog.New(slog.NewTextHandler(&logged, nil)).Info("m", "k", v)
		outputs := map[string]string{"slog": logged.String(), "Sprint": fmt.Sprint(v)}
		for _, f := range formats {
			outputs[f] = fmt.Sprintf(f, v)
		}
		for how, out := range outputs {
			for _, leak := range leaks {
				assert.NotContains(t, out, leak, "%s %s", name, how)
			}
		}
	}
	for _, f := range []string{"%v", "%s", "%q", "%+v", "%#v", "%x", "%d"} {
		assert.Equal(t, "untrusted(10 bytes)", fmt.Sprintf(f, u), f)
		assert.Equal(t, "untrusted(10 bytes)", fmt.Sprintf(f, &u), f)
	}
	assert.Equal(t, "untrusted(0 bytes)", fmt.Sprint(Untrusted{}))
}

func TestUntrustedJSON(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"zero value", Untrusted{}, `{"untrusted_onchain_data":true,"value":"","truncated":false}`},
		{"pointer", &Untrusted{}, `{"untrusted_onchain_data":true,"value":"","truncated":false}`},
		{"markup is escaped", NewUntrusted(`<"a">`), `{"untrusted_onchain_data":true,"value":"\u003c\"a\"\u003e","truncated":false}`},
		{"truncated", NewUntrusted(strings.Repeat("a", MaxTextBytes+1)), `{"untrusted_onchain_data":true,"value":"` + strings.Repeat("a", MaxTextBytes) + `","truncated":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestUntrustedIsNotDecoded(t *testing.T) {
	for _, in := range []string{
		`{"untrusted_onchain_data":true,"value":"a\u0000","truncated":false}`,
		`{"value":"x"}`, `"x"`, `{}`, `null`,
	} {
		var u Untrusted
		assert.Error(t, json.Unmarshal([]byte(in), &u), in)
		assert.Equal(t, Untrusted{}, u, in)
	}
}

func FuzzNewUntrusted(f *testing.F) {
	for _, seed := range []string{
		"", "token", "a\x00\u202e\U000E0041b", "\xff\xfe<&>\u2028",
		strings.Repeat("\ud55c", 400), strings.Repeat("<", 2000),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		got := NewUntrusted(in)
		require.True(t, utf8.ValidString(got.text()))
		require.LessOrEqual(t, len(got.text()), MaxTextBytes)
		for _, r := range got.text() {
			require.True(t, r == ' ' || !unicode.Is(unicode.Zs, r), "%U", r)
			require.True(t, unicode.IsGraphic(r), "%U", r)
			require.False(t, unicode.In(r, unicode.Zl, unicode.Zp, unicode.Variation_Selector,
				unicode.Other_Default_Ignorable_Code_Point), "%U", r)
		}
		require.Equal(t, got.text(), NewUntrusted(got.text()).text())
		require.False(t, NewUntrusted(got.text()).truncated)

		encoded, err := json.Marshal(got)
		require.NoError(t, err)
		require.True(t, json.Valid(encoded))

		answer, err := Marshal(MinBudget, []Ranked[Untrusted]{{Value: got}, {Priority: 1, Value: got}})
		require.NoError(t, err)
		require.True(t, json.Valid(answer))
		require.LessOrEqual(t, len(answer), MinBudget)
	})
}
