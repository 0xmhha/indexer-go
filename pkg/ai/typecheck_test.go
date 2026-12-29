package ai

import (
	"encoding/json"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
)

type (
	decimal  string
	status   string
	labels   []Untrusted
	loud     string
	number   int
	selfJSON struct{ N int }
	node     struct {
		Name Untrusted
		Next *node
		Kids []node
	}
	rawNode struct {
		Next *rawNode
		Name string
	}
	recursiveList []recursiveList
	recursiveMap  map[int]recursiveMap
	embedded      struct{ Note string }
	hidden        string
	octet         uint8
	wrapped       struct {
		Untrusted
		Note Untrusted
	}
)

func (loud) MarshalText() ([]byte, error)      { return nil, nil }
func (number) MarshalText() ([]byte, error)    { return nil, nil }
func (octet) MarshalText() ([]byte, error)     { return nil, nil }
func (*selfJSON) MarshalJSON() ([]byte, error) { return nil, nil }

func TestCheckAnswerType(t *testing.T) {
	trusted := []reflect.Type{reflect.TypeFor[decimal](), reflect.TypeFor[status]()}

	tests := []struct {
		name string
		in   any
		want []string
	}{
		{name: "allowed types", in: struct {
			Name    Untrusted
			Names   []*Untrusted
			Amount  decimal
			State   [2]status
			At      time.Time
			Value   *big.Int
			Hash    common.Hash
			From    *common.Address
			Count   map[uint64]Untrusted
			Raw     [4]byte
			N       int
			OK      bool
			Labels  labels
			skipped string
			Ignored string `json:"-"`
			hidden
		}{}},
		{name: "plain strings, each field", in: struct {
			A, B string
			C    []*string
		}{}, want: []string{"answer.A: string", "answer.B: string", "answer.C[]: string"}},
		{name: "a named string that is not listed", in: struct{ A hidden }{}, want: []string{"answer.A: ai.hidden"}},
		{name: "a top level string", in: "", want: []string{"answer: string"}},
		{name: "a dash that is a name", in: struct {
			A string `json:"-,"` //nolint:staticcheck // the case under test
		}{}, want: []string{"answer.A: string"}},
		{name: "an embedded unexported struct", in: struct{ embedded }{}, want: []string{"answer.embedded.Note: string"}},
		{name: "an embedded pointer to an unexported struct", in: struct{ *embedded }{}, want: []string{"answer.embedded.Note: string"}},
		{name: "a slice of bytes that write themselves", in: struct{ A []octet }{}, want: []string{"answer.A[]: ai.octet"}},
		{name: "a map keyed by a type that writes itself", in: struct{ A map[number]Untrusted }{}, want: []string{"answer.A: map[ai.number]ai.Untrusted"}},
		{name: "an embedded Untrusted takes over the encoding", in: wrapped{}, want: []string{"answer: ai.wrapped"}},
		{name: "types that cannot be judged", in: struct {
			A any
			B json.RawMessage
			C map[string]int
			D map[int]string
			E map[status]Untrusted
			F []byte
			G loud
			H number
			I selfJSON
			J error
			K func()
		}{}, want: []string{
			"answer.A: interface {}",
			"answer.B: json.RawMessage",
			"answer.C: map[string]int",
			"answer.D[]: string",
			"answer.E: map[ai.status]ai.Untrusted",
			"answer.F: []uint8",
			"answer.G: ai.loud",
			"answer.H: ai.number",
			"answer.I: ai.selfJSON",
			"answer.J: error",
			"answer.K: func()",
		}},
		{name: "a cycle ends", in: node{}},
		{name: "a cycle with a string", in: rawNode{}, want: []string{"answer.Name: string"}},
		{name: "a list of itself", in: recursiveList(nil)},
		{name: "a map of itself", in: recursiveMap(nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, CheckAnswerType(reflect.TypeOf(tt.in), trusted...))
		})
	}
}

func TestCheckAnswerTypeRefusesBadInput(t *testing.T) {
	tests := []struct {
		name    string
		answer  reflect.Type
		trusted []reflect.Type
		want    []string
	}{
		{name: "no type", want: []string{"answer: no type"}},
		{name: "string cannot be trusted", answer: reflect.TypeFor[string](), trusted: []reflect.Type{reflect.TypeFor[string]()},
			want: []string{"trusted: string is not a named string type", "answer: string"}},
		{name: "only string types can be listed", answer: reflect.TypeFor[number](), trusted: []reflect.Type{reflect.TypeFor[number](), nil},
			want: []string{"trusted: ai.number is not a named string type", "trusted: <nil> is not a named string type", "answer: ai.number"}},
		{name: "a listed type with its own encoding", answer: reflect.TypeFor[loud](), trusted: []reflect.Type{reflect.TypeFor[loud]()},
			want: []string{"answer: ai.loud"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, CheckAnswerType(tt.answer, tt.trusted...))
		})
	}
}
