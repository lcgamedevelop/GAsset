// Package tasks holds the active attempts reported by a host's work owners.
package tasks

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"time"
)

type Scope struct {
	Workspace  string `json:"workspace_id,omitempty"`
	Generation string `json:"generation,omitempty"`
	Name       string `json:"workspace_name,omitempty"`
}

type Spec struct {
	Scope           Scope  `json:"scope"`
	Kind            string `json:"kind"`
	Target          string `json:"target,omitempty"`
	Phase           string `json:"phase"`
	Unit            string `json:"unit,omitempty"`
	Control         string `json:"control,omitempty"`
	Owner           string `json:"-"`
	SourceWorkspace string `json:"-"`
	DesktopOnly     bool   `json:"-"`
}

type Record struct {
	Spec
	ID       string    `json:"id"`
	Started  time.Time `json:"started"`
	Done     int64     `json:"done"`
	Total    int64     `json:"total,omitempty"`
	Stopping bool      `json:"stopping,omitempty"`
}

type attempt struct {
	Record
	stop    func()
	project Project
}

type Registry struct {
	mu     sync.Mutex
	active map[string]*attempt
}

func New() *Registry {
	return &Registry{active: make(map[string]*attempt)}
}

type registryKey struct{}
type parentKey struct{}
type ownerKey struct{}

func WithRegistry(ctx context.Context, registry *Registry) context.Context {
	return context.WithValue(ctx, registryKey{}, registry)
}

func FromContext(ctx context.Context) *Registry {
	if ctx == nil {
		return nil
	}
	registry, _ := ctx.Value(registryKey{}).(*Registry)
	return registry
}

func WithOwner(ctx context.Context, owner string) context.Context {
	return context.WithValue(ctx, ownerKey{}, owner)
}

func Owner(ctx context.Context) string {
	owner, _ := ctx.Value(ownerKey{}).(string)
	return owner
}

// Within marks service calls made for an existing attempt, such as copying
// the individual files in an import batch.
func Within(ctx context.Context, task *Task) context.Context {
	if task == nil {
		return ctx
	}
	return context.WithValue(ctx, parentKey{}, task)
}

func HasParent(ctx context.Context) bool {
	task, _ := ctx.Value(parentKey{}).(*Task)
	return task != nil
}

type Task struct {
	registry *Registry
	id       string
}

// Project selects an authorized view of a shared attempt. Its optional stop
// closes that observer's demand. The registry owns global stopping.
type Project func(Record, func(Record) bool) (Record, func(), bool)

func (r *Registry) Start(spec Spec, stop func()) *Task {
	return r.StartShared(spec, stop, nil)
}

func (r *Registry) StartShared(spec Spec, stop func(), project Project) *Task {
	if r == nil {
		return nil
	}
	if stop == nil {
		spec.Control = ""
	} else if spec.Control == "" {
		spec.Control = "cancel"
	}
	record := Record{Spec: spec, ID: rand.Text(), Started: time.Now().UTC()}
	r.mu.Lock()
	r.active[record.ID] = &attempt{Record: record, stop: stop, project: project}
	r.mu.Unlock()
	return &Task{registry: r, id: record.ID}
}

func (t *Task) Update(phase string, done, total int64) {
	if t == nil {
		return
	}
	r := t.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	if current := r.active[t.id]; current != nil {
		current.Phase, current.Done, current.Total = phase, done, total
	}
}

func (t *Task) Finish() {
	if t == nil {
		return
	}
	r := t.registry
	r.mu.Lock()
	delete(r.active, t.id)
	r.mu.Unlock()
}

func (r *Registry) Snapshot() []Record {
	return r.SnapshotFor(nil)
}

func (r *Registry) SnapshotFor(allowed func(Record) bool) []Record {
	rows := []Record{}
	if r == nil {
		return rows
	}
	r.mu.Lock()
	attempts := make([]attempt, 0, len(r.active))
	for _, current := range r.active {
		attempts = append(attempts, *current)
	}
	r.mu.Unlock()
	for _, current := range attempts {
		if current.project != nil {
			if record, _, visible := current.project(current.Record, allowed); visible {
				rows = append(rows, record)
			}
		} else if allowed == nil || allowed(current.Record) {
			rows = append(rows, current.Record)
		}
	}
	slices.SortFunc(rows, func(a, b Record) int {
		if order := a.Started.Compare(b.Started); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return rows
}

// Stop requests the control on this attempt. The owner removes the record
// after its worker has actually stopped.
func (r *Registry) Stop(id string, allowed func(Record) bool) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	current := r.active[id]
	if current == nil || current.stop == nil {
		r.mu.Unlock()
		return false
	}
	if current.project != nil && allowed != nil {
		record, project := current.Record, current.project
		r.mu.Unlock()
		_, stop, visible := project(record, allowed)
		if visible && stop != nil {
			stop()
			return true
		}
		return false
	}
	if allowed != nil && !allowed(current.Record) {
		r.mu.Unlock()
		return false
	}
	if current.Stopping {
		r.mu.Unlock()
		return true
	}
	current.Stopping = true
	stop := current.stop
	r.mu.Unlock()
	stop()
	return true
}
