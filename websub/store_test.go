package main

import (
	"context"
	"sync"
	"time"
)

type MemoryStore struct {
	mu    sync.Mutex
	state State
	now   func() time.Time
}

func NewMemoryStore(now func() time.Time) *MemoryStore {
	return &MemoryStore{state: emptyState(), now: now}
}

func (s *MemoryStore) Read(context.Context) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return copyState(s.state), nil
}

func (s *MemoryStore) Update(_ context.Context, mutate func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := copyState(s.state)
	if err := mutate(&next); err != nil {
		return err
	}
	next.SchemaVersion = stateSchemaVersion
	next.UpdatedAt = s.now().UTC()
	s.state = next
	return nil
}

func copyState(state State) State {
	copied := state
	copied.Videos = make(map[string]Video, len(state.Videos))
	for id, video := range state.Videos {
		copied.Videos[id] = video
	}
	return copied
}
