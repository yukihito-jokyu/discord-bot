// Package patrol は巡回の本体。追う対象のページを取り、見た記事と比べて、新しい記事を store に書く。
// 書いた記事は、常駐の bot が変更通知で受け取り、要約してフォーラムに載せる。
package patrol

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core/feed"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
)

// stalePosting は、bot が載せている最中ではなく、載ったかどうか分からなくなったとみなすまでの時間。
// 1回の投稿（Discord への書き込みと記録）より十分長くする。
const stalePosting = 10 * time.Minute

// Store は状態の置き場（core/store）。
type Store interface {
	ListTargets(ctx context.Context) ([]store.Target, error)
	AddTarget(ctx context.Context, t store.Target) error
	SeenURLs(ctx context.Context, targetID string) ([]string, bool, error)
	AddSeen(ctx context.Context, targetID string, urls []string) error
	AddArticle(ctx context.Context, a store.Article) error
	RequeueFailed(ctx context.Context) (int, error)
	ExpirePosting(ctx context.Context, age time.Duration) ([]store.Article, error)
}

// Reader は対象のページを読む（core/feed）。記事が1件も取れなければエラーを返す。
type Reader interface {
	Read(ctx context.Context, pageURL, typ, pattern string) ([]feed.Item, error)
}

// Notifier は持ち主に知らせる（core/discord）。
type Notifier interface {
	Send(ctx context.Context, channelID, text string) error
}

// Patrol は追う対象を巡回する。
type Patrol struct {
	store     Store
	reader    Reader
	notifier  Notifier
	channelID string
	logger    *slog.Logger
}

// New は、取れなかった対象を channelID に知らせる Patrol を作る。
func New(s Store, r Reader, n Notifier, channelID string, logger *slog.Logger) *Patrol {
	return &Patrol{store: s, reader: r, notifier: n, channelID: channelID, logger: logger}
}

// Run は、前回載せられなかった記事を載せ直しに回してから、すべての対象を巡回する。
// 載ったかどうか分からない記事と、取れなかった対象があれば、持ち主に知らせる。
func (p *Patrol) Run(ctx context.Context) error {
	requeued, err := p.store.RequeueFailed(ctx)
	if err != nil {
		return fmt.Errorf("requeue failed articles: %w", err)
	}

	unsure, err := p.store.ExpirePosting(ctx, stalePosting)
	if err != nil {
		return fmt.Errorf("expire posting articles: %w", err)
	}

	targets, err := p.store.ListTargets(ctx)
	if err != nil {
		return fmt.Errorf("list targets: %w", err)
	}

	var problems []string

	found := 0

	for _, t := range targets {
		n, err := p.visit(ctx, t)
		if err != nil {
			p.logger.WarnContext(ctx, "visit target", "target_id", t.ID, "error", err)

			problems = append(problems, fmt.Sprintf("%s、取りに行ったけど取れなかった（%s）", t.Name, err))

			continue
		}

		found += n
	}

	p.logger.InfoContext(ctx, "patrol finished",
		"targets", len(targets), "new_articles", found, "requeued", requeued, "unsure", len(unsure),
		"problems", len(problems))

	if len(problems) == 0 && len(unsure) == 0 {
		return nil
	}

	if err := p.notifier.Send(ctx, p.channelID, report(problems, unsure)); err != nil {
		return fmt.Errorf("notify problems: %w", err)
	}

	return nil
}

// visit は1つの対象を巡回し、新しい記事を書いた数を返す。
// 初めて巡回する対象は、最新の1件だけを書き、残りは見たことにする。新しい記事は古い順に書く。
func (p *Patrol) visit(ctx context.Context, t store.Target) (int, error) {
	items, err := p.reader.Read(ctx, t.URL, t.Type, t.LinkPattern)
	if err != nil {
		return 0, fmt.Errorf("read: %w", err)
	}

	seen, visited, err := p.store.SeenURLs(ctx, t.ID)
	if err != nil {
		return 0, fmt.Errorf("get seen: %w", err)
	}

	var fresh []feed.Item

	if visited {
		for _, it := range items {
			if !slices.Contains(seen, it.URL) {
				fresh = append(fresh, it)
			}
		}
	} else {
		fresh = items[:1]
	}

	// 古い順に書く。
	for _, it := range slices.Backward(fresh) {
		a := store.Article{TargetID: t.ID, TargetName: t.Name, URL: it.URL, Title: it.Title}
		if err := p.store.AddArticle(ctx, a); err != nil {
			return 0, fmt.Errorf("add article: %w", err)
		}
	}

	urls := make([]string, 0, len(items))
	for _, it := range items {
		urls = append(urls, it.URL)
	}

	if err := p.store.AddSeen(ctx, t.ID, urls); err != nil {
		return 0, fmt.Errorf("add seen: %w", err)
	}

	return len(fresh), nil
}

// report は、取れなかった対象と、載ったかどうか分からない記事を、持ち主への知らせにまとめる。
func report(problems []string, unsure []store.Article) string {
	lines := []string{"飼い主、今朝の配達。"}

	if len(problems) > 0 {
		lines = append(lines, problems...)
		lines = append(lines, "取れなかったのは、明日また見に行く。")
	}

	if len(unsure) > 0 {
		lines = append(lines, "届いたかどうか分からないのがある。二重に届けないよう、もう持ってこない。フォーラムを見てほしい。")

		for _, a := range unsure {
			lines = append(lines, a.Title+" "+a.URL)
		}
	}

	return strings.Join(lines, "\n")
}
