package workspace

import (
	"reflect"
	"sync"
	"time"

	"github.com/legioncodeinc/interstellar-supervisor/internal/store"
)

// Usage counts every retained routine and priority record, including terminal records.
type Usage struct {
	RoutineBytes  int64
	PriorityBytes int64
}

// GlobalCounter atomically replaces one workspace's charge. The returned function
// rolls back a charge when the subsequent durable write fails.
type GlobalCounter interface {
	Charge(workspaceKey string, next Usage, limits GlobalLimits) (rollback func(), err error)
}

type counterEntry struct {
	workspaceKey string
	previous     Usage
	current      Usage
}

// MemoryCounter is a process-wide counter suitable for sharing between managers.
// Its mutex never surrounds filesystem, native protocol, or serialization work.
type MemoryCounter struct {
	mu    sync.Mutex
	usage map[string]Usage
}

func NewMemoryCounter() *MemoryCounter {
	return &MemoryCounter{usage: make(map[string]Usage)}
}

func safeAdd(left, right int64) (int64, bool) {
	if left < 0 || right < 0 {
		return 0, false
	}
	result := left + right
	return result, result >= left
}

func (counter *MemoryCounter) Charge(workspaceKey string, next Usage, limits GlobalLimits) (func(), error) {
	if !workspaceKeyPattern.MatchString(workspaceKey) || next.RoutineBytes < 0 || next.PriorityBytes < 0 {
		return nil, ErrInvalidInput
	}
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if counter.usage == nil {
		counter.usage = make(map[string]Usage)
	}
	previous := counter.usage[workspaceKey]
	var routineTotal, priorityTotal int64
	for key, usage := range counter.usage {
		if key == workspaceKey {
			continue
		}
		var ok bool
		routineTotal, ok = safeAdd(routineTotal, usage.RoutineBytes)
		if !ok {
			return nil, ErrStoreFull
		}
		priorityTotal, ok = safeAdd(priorityTotal, usage.PriorityBytes)
		if !ok {
			return nil, ErrPriorityCapacityExhausted
		}
	}
	var ok bool
	routineTotal, ok = safeAdd(routineTotal, next.RoutineBytes)
	if !ok || (limits.MaxBytesAllWorkspaces > 0 && routineTotal > limits.MaxBytesAllWorkspaces) {
		return nil, ErrStoreFull
	}
	priorityTotal, ok = safeAdd(priorityTotal, next.PriorityBytes)
	if !ok || (limits.ReservedPriorityBytesAllWorkspaces > 0 && priorityTotal > limits.ReservedPriorityBytesAllWorkspaces) {
		return nil, ErrPriorityCapacityExhausted
	}
	counter.usage[workspaceKey] = next
	var once sync.Once
	return func() {
		once.Do(func() {
			counter.mu.Lock()
			counter.usage[workspaceKey] = previous
			counter.mu.Unlock()
		})
	}, nil
}

func (counter *MemoryCounter) Snapshot() map[string]Usage {
	counter.mu.Lock()
	defer counter.mu.Unlock()
	result := make(map[string]Usage, len(counter.usage))
	for key, usage := range counter.usage {
		result[key] = usage
	}
	return result
}

type Manager struct {
	store   *store.Store
	counter GlobalCounter
	limits  Limits
	now     func() time.Time

	mu     sync.Mutex
	actors map[string]*Actor
	locks  map[string]*sync.Mutex
}

func NewManager(state *store.Store, counter GlobalCounter, limits Limits) (*Manager, error) {
	if state == nil || limits.MaxWorkspaces > MaxConfiguredWorkspaces {
		return nil, ErrInvalidInput
	}
	if counter == nil {
		counter = NewMemoryCounter()
	}
	return &Manager{
		store: state, counter: counter, limits: normalizeLimits(limits),
		now: time.Now, actors: make(map[string]*Actor), locks: make(map[string]*sync.Mutex),
	}, nil
}

// SetClock installs a test clock before actors are opened. It is not safe to race with operations.
func (manager *Manager) SetClock(clock func() time.Time) {
	if clock == nil {
		manager.now = time.Now
		return
	}
	manager.now = clock
}

func bindingPath(key string) string { return "projects/" + key + "/binding.json" }
func rosterPath(key string) string  { return "projects/" + key + "/roster.json" }
func healthPath(key string) string  { return "projects/" + key + "/health.json" }

func (manager *Manager) workspaceLock(key string) *sync.Mutex {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	lock := manager.locks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		manager.locks[key] = lock
	}
	return lock
}

func validWorkspaceKey(key string) error {
	if !workspaceKeyPattern.MatchString(key) {
		return ErrWorkspaceScopeRejected
	}
	return nil
}

func (manager *Manager) Bind(input BindInput) (Binding, error) {
	binding, err := NewBinding(input, manager.now())
	if err != nil {
		return Binding{}, err
	}
	lock := manager.workspaceLock(binding.WorkspaceKey)
	lock.Lock()
	defer lock.Unlock()
	manager.mu.Lock()
	_, active := manager.actors[binding.WorkspaceKey]
	manager.mu.Unlock()
	if active {
		return Binding{}, ErrWorkspaceCollision
	}
	path := bindingPath(binding.WorkspaceKey)
	var existing Binding
	err = manager.store.ReadJSON(path, &existing)
	if err == nil {
		if validateBinding(existing) != nil {
			return Binding{}, storageCorrupt(errInvalidBinding())
		}
		if !reflect.DeepEqual(existing.CanonicalIdentity, binding.CanonicalIdentity) ||
			!reflect.DeepEqual(existing.Workspace, binding.Workspace) ||
			existing.WorkspacePathHash != binding.WorkspacePathHash {
			return Binding{}, ErrWorkspaceCollision
		}
		if existing.UnmanagedAt != "" {
			return Binding{}, ErrWorkspaceDisabled
		}
		return existing, nil
	}
	if !store.IsNotFound(err) {
		return Binding{}, err
	}
	projects, listErr := manager.store.List("projects")
	if listErr != nil && !store.IsNotFound(listErr) {
		return Binding{}, ErrInvalidInput
	}
	registered := 0
	for _, project := range projects {
		if project.Directory {
			prior, e := manager.loadBinding(project.Name)
			if e != nil {
				return Binding{}, e
			}
			if prior.UnmanagedAt == "" {
				registered++
			}
		}
	}
	if registered >= normalizeLimits(manager.limits).MaxWorkspaces {
		return Binding{}, ErrWorkspaceLimitExceeded
	}
	if err := manager.store.WriteJSON(path, binding); err != nil {
		return Binding{}, err
	}
	return binding, nil
}

func errInvalidBinding() error { return ErrWorkspaceCollision }

func storageCorrupt(err error) error {
	return &StorageError{Cause: err}
}

// StorageError marks malformed durable input separately from live I/O rejection.
type StorageError struct{ Cause error }

func (errorValue *StorageError) Error() string { return "storageRejected" }
func (errorValue *StorageError) Unwrap() error { return store.ErrStorageRejected }

func (manager *Manager) loadBinding(key string) (Binding, error) {
	if err := validWorkspaceKey(key); err != nil {
		return Binding{}, err
	}
	var binding Binding
	if err := manager.store.ReadJSON(bindingPath(key), &binding); err != nil {
		if store.IsNotFound(err) {
			return Binding{}, ErrWorkspaceUnknown
		}
		return Binding{}, err
	}
	if err := validateBinding(binding); err != nil {
		return Binding{}, storageCorrupt(err)
	}
	return binding, nil
}

// Workspace returns the sole actor for key in this manager. Loading is fenced per key.
func (manager *Manager) Workspace(key string) (*Actor, error) {
	if err := validWorkspaceKey(key); err != nil {
		return nil, err
	}
	manager.mu.Lock()
	actor := manager.actors[key]
	manager.mu.Unlock()
	if actor != nil {
		return actor, nil
	}
	lock := manager.workspaceLock(key)
	lock.Lock()
	defer lock.Unlock()
	manager.mu.Lock()
	actor = manager.actors[key]
	manager.mu.Unlock()
	if actor != nil {
		return actor, nil
	}
	binding, err := manager.loadBinding(key)
	if err != nil {
		return nil, err
	}
	actor, err = openActor(manager.store, binding, manager.counter, manager.limits, manager.now)
	if err != nil {
		return nil, err
	}
	manager.mu.Lock()
	manager.actors[key] = actor
	manager.mu.Unlock()
	return actor, nil
}

func (manager *Manager) Binding(key string) (Binding, error) {
	actor, err := manager.Workspace(key)
	if err != nil {
		return Binding{}, err
	}
	return actor.Binding(), nil
}
