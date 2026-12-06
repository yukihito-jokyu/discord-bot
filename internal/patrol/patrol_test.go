package patrol_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core/feed"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/patrol"
)

var errFetch = errors.New("HTTP 500")

type fakeStore struct {
	targets  []store.Target
	seen     map[string][]string
	articles []store.Article
	requeued bool
	unsure   []store.Article
}

func (s *fakeStore) ListTargets(context.Context) ([]store.Target, error) { return s.targets, nil }

func (s *fakeStore) AddTarget(_ context.Context, t store.Target) error {
	for _, x := range s.targets {
		if x.ID == t.ID {
			return store.ErrTargetExists
		}
	}

	s.targets = append(s.targets, t)

	return nil
}

func (s *fakeStore) SeenURLs(_ context.Context, id string) ([]string, bool, error) {
	urls, ok := s.seen[id]

	return urls, ok, nil
}

func (s *fakeStore) AddSeen(_ context.Context, id string, urls []string) error {
	s.seen[id] = append(slices.Clone(urls), s.seen[id]...)

	return nil
}

func (s *fakeStore) AddArticle(_ context.Context, a store.Article) error {
	s.articles = append(s.articles, a)

	return nil
}

func (s *fakeStore) RequeueFailed(context.Context) (int, error) {
	s.requeued = true

	return 0, nil
}

func (s *fakeStore) ExpirePosting(context.Context, time.Duration) ([]store.Article, error) {
	return s.unsure, nil
}

type fakeReader map[string][]feed.Item

func (r fakeReader) Read(_ context.Context, url, _, _ string) ([]feed.Item, error) {
	items, ok := r[url]
	if !ok {
		return nil, errFetch
	}

	return items, nil
}

type fakeNotifier struct {
	texts []string
}

func (n *fakeNotifier) Send(_ context.Context, _, text string) error {
	n.texts = append(n.texts, text)

	return nil
}

func TestRun(t *testing.T) {
	t.Parallel()

	s := &fakeStore{
		targets: []store.Target{
			{ID: "first", Name: "First", URL: "first"},
			{ID: "known", Name: "Known", URL: "known"},
			{ID: "broken", Name: "Broken", URL: "broken"},
		},
		seen:   map[string][]string{"known": {"k1"}},
		unsure: []store.Article{{Title: "Lost", URL: "https://example.com/lost"}},
	}
	r := fakeReader{
		"first": {{URL: "f3"}, {URL: "f2"}, {URL: "f1"}},
		"known": {{URL: "k3"}, {URL: "k2"}, {URL: "k1"}},
	}
	n := &fakeNotifier{}

	if err := patrol.New(s, r, n, "request", slog.New(slog.DiscardHandler)).Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if !s.requeued {
		t.Error("failed articles were not requeued")
	}

	// 初めての対象は最新の1件だけ、知っている対象は新しいものを古い順に。
	got := make([]string, 0, len(s.articles))
	for _, a := range s.articles {
		got = append(got, a.URL)
	}

	if want := []string{"f3", "k2", "k3"}; !slices.Equal(got, want) {
		t.Errorf("articles = %v, want %v", got, want)
	}

	if !slices.Contains(s.seen["first"], "f1") {
		t.Errorf("older articles of a new target were not marked seen: %v", s.seen["first"])
	}

	if len(n.texts) != 1 || !strings.Contains(n.texts[0], "Broken") ||
		!strings.Contains(n.texts[0], "Lost https://example.com/lost") {
		t.Errorf("notifications = %v", n.texts)
	}
}

func TestImport(t *testing.T) {
	t.Parallel()

	s := &fakeStore{targets: []store.Target{{ID: "a"}}, seen: map[string][]string{}}
	watch := []byte(`{"time":"07:00","targets":[
		{"id":"a","name":"A","url":"https://a","type":"rss","added":"2026-11-24"},
		{"id":"b","name":"B","url":"https://b","type":"page","link_pattern":"^x$","added":"2026-11-29"}]}`)
	seen := []byte(`{"a":["a1"],"b":["b2","b1"]}`)

	added, err := patrol.Import(t.Context(), s, watch, seen)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}

	if added != 1 {
		t.Errorf("added = %d, want 1", added)
	}

	if s.targets[1].LinkPattern != "^x$" || s.targets[1].Added != "2026-11-29" {
		t.Errorf("imported target = %+v", s.targets[1])
	}

	if !slices.Equal(s.seen["b"], []string{"b2", "b1"}) || !slices.Equal(s.seen["a"], []string{"a1"}) {
		t.Errorf("seen = %v", s.seen)
	}
}
