// Package projection holds the registry of the independent projections of a
// managed feed: the workers a feed's settings name in projections.
//
// The engine (pkg/app) builds the registry, validates the settings with it
// and makes one task per configured name. A registry is an instance; the
// package has no registry of its own, and nothing registers from init.
//
// What a worker reads and writes is in D, which the builder chooses, so this
// package imports no storage, chain profile or node client.
//
// A Signal wakes workers that wait for new data before their poll interval
// ends. It reaches only its own process: what another process commits to the
// same store is found by polling.
package projection

import (
	"context"
	"fmt"
)

// Task runs one projection until ctx ends or it fails.
type Task = func(ctx context.Context) error

// Descriptor describes one projection to a registry whose workers take D.
type Descriptor[D any] struct {
	// Name is what the settings list, and the name of the worker's cursor.
	Name string
	// Definition is the definition under which the worker keeps its cursor.
	// It is part of the cursor identity and may depend on d. The registry
	// does not read it.
	Definition func(d D) string
	// Run runs the worker until ctx ends or it fails.
	Run func(ctx context.Context, d D) error
}

// Registry is a set of descriptors by name. Register all of them before the
// registry is shared; reading it is then safe from several goroutines.
type Registry[D any] struct {
	descriptors map[string]Descriptor[D]
}

// New returns an empty registry.
func New[D any]() *Registry[D] {
	return &Registry[D]{descriptors: map[string]Descriptor[D]{}}
}

// Register adds d. It refuses an empty name, a name already registered and a
// descriptor without Definition or Run.
func (r *Registry[D]) Register(d Descriptor[D]) error {
	if d.Name == "" {
		return fmt.Errorf("projection: empty name")
	}
	if d.Definition == nil {
		return fmt.Errorf("projection: %q has no definition", d.Name)
	}
	if d.Run == nil {
		return fmt.Errorf("projection: %q has no run function", d.Name)
	}
	if r.Supported(d.Name) {
		return fmt.Errorf("projection: %q is already registered", d.Name)
	}
	r.descriptors[d.Name] = d
	return nil
}

// Supported reports whether name is registered.
func (r *Registry[D]) Supported(name string) bool {
	_, ok := r.descriptors[name]
	return ok
}

// Tasks returns one task per name, in the order of names, each running its
// descriptor with d. A name listed twice gives two tasks. An unknown name is
// an error and gives no task.
func (r *Registry[D]) Tasks(names []string, d D) ([]Task, error) {
	tasks := make([]Task, 0, len(names))
	for _, name := range names {
		descriptor, ok := r.descriptors[name]
		if !ok {
			return nil, fmt.Errorf("projection: unknown name %q", name)
		}
		tasks = append(tasks, func(ctx context.Context) error { return descriptor.Run(ctx, d) })
	}
	return tasks, nil
}
