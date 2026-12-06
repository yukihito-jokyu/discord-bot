package quota

import (
	"context"
	"testing"
	"time"
)

type fakeStore struct {
	counts map[string]int
}

func (s *fakeStore) UseQuota(_ context.Context, key string, limit int) (bool, error) {
	if s.counts[key] >= limit {
		return false, nil
	}

	s.counts[key]++

	return true, nil
}

func TestTake(t *testing.T) {
	t.Parallel()

	s := &fakeStore{counts: map[string]int{}}
	c := New(s, map[string]int{"exa": 1})
	// 日本時間では 12 月 1 日の 0 時半なので、12 月として数える。
	c.now = func() time.Time { return time.Date(2026, time.November, 30, 15, 30, 0, 0, time.UTC) }

	for i, want := range []bool{true, false} {
		got, err := c.Take(t.Context(), "exa")
		if err != nil || got != want {
			t.Errorf("Take() #%d = %v, %v; want %v, nil", i, got, err, want)
		}
	}

	if s.counts["exa-2026-12"] != 1 {
		t.Errorf("counts = %v, want exa-2026-12: 1", s.counts)
	}

	if got, err := c.Take(t.Context(), "unknown"); err != nil || got {
		t.Errorf("Take(unknown) = %v, %v; want false, nil", got, err)
	}
}
