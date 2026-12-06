package secret_test

import (
	"errors"
	"testing"

	"github.com/yukihito-jokyu/discord-bot/internal/core/secret"
)

func TestLoad(t *testing.T) {
	t.Parallel()

	env := map[string]string{"A": "a", "B": "b"}
	getenv := func(name string) string { return env[name] }

	got, err := secret.Load(getenv, []string{"A", "B"}, []string{"C"})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got["A"] != "a" || got["B"] != "b" || got["C"] != "" {
		t.Errorf("Load() = %v", got)
	}

	if _, err := secret.Load(getenv, []string{"A", "D"}, nil); !errors.Is(err, secret.ErrMissing) {
		t.Errorf("Load() with missing D error = %v, want ErrMissing", err)
	}
}
