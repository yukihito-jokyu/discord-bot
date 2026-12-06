package store_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store/storetest"
)

func TestTargets(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()

	b := store.Target{ID: "b", Name: "B", URL: "https://b.example/feed", Type: "rss", Added: "2026-12-03"}
	a := store.Target{
		ID:          "a",
		Name:        "A",
		URL:         "https://a.example/",
		Type:        "page",
		LinkPattern: "^x$",
		Added:       "2026-12-03",
	}

	for _, tg := range []store.Target{b, a} {
		if err := s.AddTarget(ctx, tg); err != nil {
			t.Fatalf("AddTarget(%s) error = %v", tg.ID, err)
		}
	}

	if err := s.AddTarget(ctx, store.Target{ID: "c", URL: a.URL}); !errors.Is(err, store.ErrTargetExists) {
		t.Errorf("AddTarget(same url) error = %v, want ErrTargetExists", err)
	}

	sameID := store.Target{ID: "a", URL: "https://other.example/"}
	if err := s.AddTarget(ctx, sameID); !errors.Is(err, store.ErrTargetExists) {
		t.Errorf("AddTarget(same id) error = %v, want ErrTargetExists", err)
	}

	got, err := s.ListTargets(ctx)
	if err != nil {
		t.Fatalf("ListTargets() error = %v", err)
	}

	if want := []store.Target{a, b}; !slices.Equal(got, want) {
		t.Errorf("ListTargets() = %+v, want %+v", got, want)
	}
}

func TestSeen(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()

	if _, ok, err := s.SeenURLs(ctx, "t"); err != nil || ok {
		t.Fatalf("SeenURLs() before patrol = ok %v, err %v; want false, nil", ok, err)
	}

	if err := s.AddSeen(ctx, "t", []string{"u2", "u1"}); err != nil {
		t.Fatalf("AddSeen() error = %v", err)
	}

	if err := s.AddSeen(ctx, "t", []string{"u3", "u2"}); err != nil {
		t.Fatalf("AddSeen() error = %v", err)
	}

	got, ok, err := s.SeenURLs(ctx, "t")
	if err != nil || !ok {
		t.Fatalf("SeenURLs() = ok %v, err %v", ok, err)
	}

	if want := []string{"u3", "u2", "u1"}; !slices.Equal(got, want) {
		t.Errorf("SeenURLs() = %v, want %v", got, want)
	}

	// 巡回したしるしは、URL がなくても残す。
	if err := s.AddSeen(ctx, "empty", nil); err != nil {
		t.Fatalf("AddSeen(nil) error = %v", err)
	}

	if _, ok, err := s.SeenURLs(ctx, "empty"); err != nil || !ok {
		t.Errorf("SeenURLs(empty) = ok %v, err %v; want true, nil", ok, err)
	}
}

func TestArticles(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()

	a := store.Article{TargetID: "t", TargetName: "T", URL: "https://t.example/1", Title: "one"}
	id := store.ArticleID(a.TargetID, a.URL)

	for range 2 { // 二重に足しても1件のまま
		if err := s.AddArticle(ctx, a); err != nil {
			t.Fatalf("AddArticle() error = %v", err)
		}
	}

	got, err := s.GetArticle(ctx, id)
	if err != nil {
		t.Fatalf("GetArticle() error = %v", err)
	}

	if got.ID != id || got.Title != "one" || got.Status != store.StatusNew {
		t.Errorf("GetArticle() = %+v", got)
	}

	if markErr := s.MarkFailed(ctx, id, "boom"); markErr != nil {
		t.Fatalf("MarkFailed() error = %v", markErr)
	}

	n, err := s.RequeueFailed(ctx)
	if err != nil || n != 1 {
		t.Fatalf("RequeueFailed() = %d, %v; want 1, nil", n, err)
	}

	if markErr := s.MarkPosted(ctx, id, "thread"); markErr != nil {
		t.Fatalf("MarkPosted() error = %v", markErr)
	}

	got, err = s.GetArticle(ctx, id)
	if err != nil {
		t.Fatalf("GetArticle() error = %v", err)
	}

	if got.Status != store.StatusPosted || got.ThreadID != "thread" {
		t.Errorf("GetArticle() after posted = %+v", got)
	}

	if _, err := s.GetArticle(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetArticle(missing) error = %v, want ErrNotFound", err)
	}
}

// NOTIFY はデータベース全体に届き、ほかのテストの記事が混ざるので、このテストだけは並べて動かさない。
//
//nolint:paralleltest // 上の理由で、並べて動かすテストより先に1つだけで動かす
func TestWatchNewArticles(t *testing.T) {
	s := storetest.New(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	before := store.Article{TargetID: "t", URL: "https://t.example/before"}
	if err := s.AddArticle(ctx, before); err != nil {
		t.Fatalf("AddArticle() error = %v", err)
	}

	ids := make(chan string, 4)
	done := make(chan error, 1)

	go func() {
		done <- s.WatchNewArticles(ctx, func(_ context.Context, id string) { ids <- id })
	}()

	if got := <-ids; got != store.ArticleID("t", before.URL) {
		t.Errorf("first id = %s, want the article added before watching", got)
	}

	after := store.Article{TargetID: "t", URL: "https://t.example/after"}
	if err := s.AddArticle(ctx, after); err != nil {
		t.Fatalf("AddArticle() error = %v", err)
	}

	if got := <-ids; got != store.ArticleID("t", after.URL) {
		t.Errorf("second id = %s, want the article added while watching", got)
	}

	cancel()

	if err := <-done; err != nil {
		t.Errorf("WatchNewArticles() error = %v", err)
	}
}

func TestUseQuota(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)

	got := make([]bool, 0, 3)

	for range 3 {
		ok, err := s.UseQuota(t.Context(), "exa-2026-12", 2)
		if err != nil {
			t.Fatalf("UseQuota() error = %v", err)
		}

		got = append(got, ok)
	}

	if want := []bool{true, true, false}; !slices.Equal(got, want) {
		t.Errorf("UseQuota() = %v, want %v", got, want)
	}
}

func TestUseQuotaConcurrent(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)

	const (
		limit   = 5
		callers = 30
	)

	var (
		wg      sync.WaitGroup
		allowed atomic.Int32
		failed  atomic.Int32
	)

	// 同時に呼んでも、ちょうど上限の数だけ許す。
	for range callers {
		wg.Go(func() {
			ok, err := s.UseQuota(t.Context(), "fetch-2026-12", limit)

			switch {
			case err != nil:
				failed.Add(1)
			case ok:
				allowed.Add(1)
			}
		})
	}

	wg.Wait()

	if got := allowed.Load(); got != limit || failed.Load() != 0 {
		t.Errorf("allowed = %d, failed = %d; want %d, 0", got, failed.Load(), limit)
	}
}

func TestClaimAndExpire(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()

	a := store.Article{TargetID: "t", TargetName: "T", URL: "https://example.com/a", Title: "A"}
	if err := s.AddArticle(ctx, a); err != nil {
		t.Fatalf("AddArticle() error = %v", err)
	}

	id := store.ArticleID(a.TargetID, a.URL)

	// 載せる印を付けられるのは1回だけ。2回目は、もう載せようとしている記事なので false。
	for i, want := range []bool{true, false} {
		got, err := s.ClaimArticle(ctx, id)
		if err != nil || got != want {
			t.Fatalf("ClaimArticle() #%d = %v, %v; want %v", i+1, got, err, want)
		}
	}

	// 印を付けたばかりの記事は、載せている最中かもしれないので変えない。
	if got, err := s.ExpirePosting(ctx, time.Hour); err != nil || len(got) != 0 {
		t.Fatalf("ExpirePosting(1h) = %v, %v; want none", got, err)
	}

	// 載せ直しにも回さない。
	if n, err := s.RequeueFailed(ctx); err != nil || n != 0 {
		t.Fatalf("RequeueFailed() = %d, %v; want 0", n, err)
	}

	got, err := s.ExpirePosting(ctx, 0)
	if err != nil || len(got) != 1 || got[0].ID != id || got[0].Title != "A" {
		t.Fatalf("ExpirePosting(0) = %+v, %v; want the article", got, err)
	}

	if a, err := s.GetArticle(ctx, id); err != nil || a.Status != store.StatusUnsure {
		t.Fatalf("status = %q, %v; want %q", a.Status, err, store.StatusUnsure)
	}

	// 載ったか分からない記事は、もう載せる印を付けられない。
	if ok, err := s.ClaimArticle(ctx, id); err != nil || ok {
		t.Fatalf("ClaimArticle() after expire = %v, %v; want false", ok, err)
	}
}

func TestExpireKeepsPosted(t *testing.T) {
	t.Parallel()

	s := storetest.New(t)
	ctx := t.Context()

	a := store.Article{TargetID: "t", URL: "https://example.com/b"}
	if err := s.AddArticle(ctx, a); err != nil {
		t.Fatalf("AddArticle() error = %v", err)
	}

	id := store.ArticleID(a.TargetID, a.URL)

	if _, err := s.ClaimArticle(ctx, id); err != nil {
		t.Fatalf("ClaimArticle() error = %v", err)
	}

	if err := s.MarkPosted(ctx, id, "thread"); err != nil {
		t.Fatalf("MarkPosted() error = %v", err)
	}

	if got, err := s.ExpirePosting(ctx, 0); err != nil || len(got) != 0 {
		t.Fatalf("ExpirePosting() = %v, %v; want none", got, err)
	}
}
