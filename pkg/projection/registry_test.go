package projection_test

import (
	"context"
	"errors"
	"testing"

	"github.com/0xmhha/indexer-go/pkg/projection"
	"github.com/stretchr/testify/require"
)

func descriptor(name string, run func(context.Context, string) error) projection.Descriptor[string] {
	return projection.Descriptor[string]{Name: name, Definition: func(d string) string { return name + "/" + d }, Run: run}
}

func nothing(context.Context, string) error { return nil }

func TestRegisterRefusesIncompleteAndRepeatedDescriptors(t *testing.T) {
	cases := []struct {
		name string
		d    projection.Descriptor[string]
		want string
	}{
		{name: "empty name", d: descriptor("", nothing), want: "projection: empty name"},
		{name: "no definition", d: projection.Descriptor[string]{Name: "b", Run: nothing}, want: `projection: "b" has no definition`},
		{name: "no run", d: descriptor("b", nil), want: `projection: "b" has no run function`},
		{name: "duplicate", d: descriptor("a", nothing), want: `projection: "a" is already registered`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := projection.New[string]()
			require.NoError(t, r.Register(descriptor("a", nothing)))
			require.EqualError(t, r.Register(tc.d), tc.want)
			require.True(t, r.Supported("a"))
			require.False(t, r.Supported("b"))
			require.False(t, r.Supported(""))
		})
	}
}

// Registries are instances: one does not see another's names.
func TestRegistriesAreSeparate(t *testing.T) {
	a, b := projection.New[string](), projection.New[string]()
	require.NoError(t, a.Register(descriptor("a", nothing)))
	require.False(t, b.Supported("a"))
}

func TestTasksFollowTheNames(t *testing.T) {
	var ran []string
	stop := errors.New("stop")
	r := projection.New[string]()
	for _, name := range []string{"a", "b"} {
		require.NoError(t, r.Register(descriptor(name, func(_ context.Context, d string) error {
			ran = append(ran, name+":"+d)
			return stop
		})))
	}
	tasks, err := r.Tasks([]string{"b", "a", "b"}, "deps")
	require.NoError(t, err)
	require.Len(t, tasks, 3)
	require.Empty(t, ran, "Tasks runs nothing")
	for _, task := range tasks {
		require.ErrorIs(t, task(t.Context()), stop)
	}
	require.Equal(t, []string{"b:deps", "a:deps", "b:deps"}, ran)

	tasks, err = r.Tasks(nil, "deps")
	require.NoError(t, err)
	require.Empty(t, tasks)

	tasks, err = r.Tasks([]string{"a", "c"}, "deps")
	require.EqualError(t, err, `projection: unknown name "c"`)
	require.Nil(t, tasks)
}
