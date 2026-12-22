package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/aopontann/niji-tuu/internal"
)

func TestCommitAndPublish(t *testing.T) {
	videos := []internal.Video{{ID: "a"}, {ID: "b"}}
	for _, tc := range []struct {
		name                  string
		videos                []internal.Video
		commitErr, publishErr error
		wantCalls             int
	}{
		{"success", videos, nil, nil, 1},
		{"empty", nil, nil, nil, 0},
		{"commit failed", videos, errors.New("commit"), nil, 0},
		{"publish failed", videos, nil, errors.New("publish"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			committed := false
			calls := 0
			err := commitAndPublish(func() error {
				committed = tc.commitErr == nil
				return tc.commitErr
			}, tc.videos, func(ids []string) error {
				calls++
				if !committed || !slices.Equal(ids, []string{"a", "b"}) {
					t.Errorf("committed=%t ids=%v", committed, ids)
				}
				return tc.publishErr
			})
			if err != tc.commitErr || calls != tc.wantCalls {
				t.Errorf("error=%v calls=%d", err, calls)
			}
		})
	}
}
