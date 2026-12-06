package target_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core/feed"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/target"
)

type fakeStore struct {
	targets []store.Target
}

func (s *fakeStore) ListTargets(context.Context) ([]store.Target, error) {
	return s.targets, nil
}

func (s *fakeStore) AddTarget(_ context.Context, t store.Target) error {
	for _, x := range s.targets {
		if x.ID == t.ID || x.URL == t.URL {
			return store.ErrTargetExists
		}
	}

	s.targets = append(s.targets, t)

	return nil
}

type fakeReader struct{}

func (fakeReader) Read(context.Context, string, string, string) ([]feed.Item, error) {
	return []feed.Item{{Title: "v2", URL: "https://example.com/v2"}}, nil
}

func (fakeReader) Preview(_ context.Context, _, pattern string) (string, []feed.Item, error) {
	if pattern == "" {
		return feed.TypePage, nil, feed.ErrNoPattern
	}

	return feed.TypePage, []feed.Item{{Title: "v2", URL: "https://example.com/v2"}}, nil
}

func TestAdd(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		wantErr bool
		want    string
	}{
		{
			name:  "RSS を登録する",
			input: `{"id":"claude-code","name":"Claude Code","url":"https://example.com/feed","type":"rss"}`,
			want:  "登録した",
		},
		{
			name: "一覧のページを登録する",
			input: `{"id":"news","name":"News","url":"https://example.com/news",` +
				`"type":"page","link_pattern":"^https://example\\.com/news/.+$"}`,
			want: "登録した",
		},
		{
			name:  "同じ URL は足さない",
			input: `{"id":"other","name":"Other","url":"https://example.com/old","type":"rss"}`,
			want:  "もう登録されている",
		},
		{
			name:    "ID に大文字は使えない",
			input:   `{"id":"Bad","name":"Bad","url":"https://example.com/x","type":"rss"}`,
			wantErr: true,
		},
		{
			name:    "名前は20文字まで",
			input:   `{"id":"long","name":"123456789012345678901","url":"https://example.com/x","type":"rss"}`,
			wantErr: true,
		},
		{
			name:    "page には link_pattern が要る",
			input:   `{"id":"page","name":"Page","url":"https://example.com/x","type":"page"}`,
			wantErr: true,
		},
		{
			name:    "壊れた正規表現は登録しない",
			input:   `{"id":"page","name":"Page","url":"https://example.com/x","type":"page","link_pattern":"("}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{targets: []store.Target{{ID: "old", URL: "https://example.com/old"}}}

			got, err := tools(s)["add_target"].Run(t.Context(), []byte(tt.input))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Run() error = %v, wantErr %v", err, tt.wantErr)
			}

			if !strings.Contains(got, tt.want) {
				t.Errorf("Run() = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestAddSetsDate(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}

	input := `{"id":"a","name":"A","url":"https://example.com/feed","type":"rss"}`
	if _, err := tools(s)["add_target"].Run(t.Context(), []byte(input)); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if len(s.targets) != 1 || len(s.targets[0].Added) != len(time.DateOnly) {
		t.Errorf("targets = %+v", s.targets)
	}
}

func TestPreviewAndList(t *testing.T) {
	t.Parallel()

	s := &fakeStore{targets: []store.Target{{ID: "a", Name: "A", URL: "https://example.com/a"}}}
	m := tools(s)

	got, err := m["preview_feed"].Run(t.Context(), []byte(`{"url":"https://example.com/news"}`))
	if err != nil || !strings.Contains(got, "link_pattern") {
		t.Errorf("preview without pattern = %q, %v", got, err)
	}

	got, err = m["preview_feed"].Run(t.Context(), []byte(`{"url":"https://example.com/news","link_pattern":"x"}`))
	if err != nil || !strings.Contains(got, "https://example.com/v2") {
		t.Errorf("preview with pattern = %q, %v", got, err)
	}

	got, err = m["list_targets"].Run(t.Context(), nil)
	if err != nil || got != "A\nhttps://example.com/a" {
		t.Errorf("list = %q, %v", got, err)
	}
}

func tools(s *fakeStore) map[string]tool.Tool {
	m := map[string]tool.Tool{}
	for _, t := range target.Tools(s, fakeReader{}) {
		m[t.Name()] = t
	}

	return m
}
