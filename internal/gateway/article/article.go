// Package article は、巡回が store に書いた新しい記事を、知らせ（LISTEN/NOTIFY）で受け取る入り口。
// 受け取った記事を共通の Request にして、pipeline に渡す。
package article

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
)

// Watcher は新しい記事を見張る（core/store）。
type Watcher interface {
	WatchNewArticles(ctx context.Context, fn func(ctx context.Context, id string)) error
}

// Handler は Request を処理する（pipeline）。
type Handler interface {
	Handle(ctx context.Context, req request.Request) (request.Response, error)
}

// Gateway は新しい記事を Request にして handler に渡す。
type Gateway struct {
	watcher Watcher
	handler Handler
	logger  *slog.Logger
}

// New は Gateway を作る。
func New(watcher Watcher, handler Handler, logger *slog.Logger) *Gateway {
	return &Gateway{watcher: watcher, handler: handler, logger: logger}
}

// Run は ctx が終わるまで新しい記事を見張り、1件ずつ順に handler に渡す。
// 記事の投稿は feature が行うので、Response は使わない。
func (g *Gateway) Run(ctx context.Context) error {
	err := g.watcher.WatchNewArticles(ctx, func(ctx context.Context, id string) {
		req := request.Request{Source: request.SourceArticle, ArticleID: id}

		if _, err := g.handler.Handle(ctx, req); err != nil {
			g.logger.ErrorContext(ctx, "handle article", "article_id", id, "error", err)
		}
	})
	if err != nil {
		return fmt.Errorf("watch new articles: %w", err)
	}

	return nil
}
