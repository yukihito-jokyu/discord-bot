// Package digest は、巡回が見つけた新しい記事を要約し、フォーラムに載せる feature。
// 記事1つがフォーラムの投稿1つ。タグは追う対象の名前。
package digest

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/core/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/core/runes"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
)

// maxReason は、持ち主に知らせる失敗の理由の文字数の上限。
const maxReason = 200

//go:embed prompt.md
var prompt string

// Feature は新しい記事を要約して載せる feature。
type Feature struct {
	forumID   string
	requestID string
}

// New は、forumID のフォーラムに載せ、載せられなかったときは requestID のチャンネルで知らせる feature を作る。
func New(forumID, requestID string) *Feature {
	return &Feature{forumID: forumID, requestID: requestID}
}

// Name は feature の名前を返す。
func (*Feature) Name() string {
	return "digest"
}

// Handle は記事を要約してフォーラムに載せる。載せられなければ、次の巡回で載せ直すよう記録し、持ち主に知らせる。
// 載せる直前に記事を StatusPosting にする。そのあと載ったかどうか分からなくなったとき（時間切れ、bot が止まった、
// 記録の失敗）は StatusPosting のまま残し、二重に載せないよう載せ直さない。巡回がそれを持ち主に知らせる。
// 投稿は自分で行うので、Response は空で返す。
func (f *Feature) Handle(ctx context.Context, req request.Request, deps core.Deps) (request.Response, error) {
	a, err := deps.Store.GetArticle(ctx, req.ArticleID)
	if err != nil {
		return request.Response{}, fmt.Errorf("get article: %w", err)
	}

	if a.Status != store.StatusNew {
		return request.Response{}, nil
	}

	summary, err := deps.Agent.Run(ctx, agent.Session{
		System:  prompt,
		History: []agent.Message{{Role: agent.RoleUser, Text: deps.Guard.Article(ctx, a.Title, a.URL)}},
		Tools:   deps.Tools.Select([]string{"fetch_page"}),
		Filter:  deps.Guard,
	})
	if err != nil {
		return request.Response{}, f.fail(ctx, deps, a, fmt.Errorf("summarize: %w", err))
	}

	claimed, err := deps.Store.ClaimArticle(ctx, a.ID)
	if err != nil {
		return request.Response{}, fmt.Errorf("claim article: %w", err)
	}

	if !claimed {
		return request.Response{}, nil
	}

	title := a.Title
	if title == "" {
		title = a.URL
	}

	threadID, err := deps.Discord.CreateForumPost(
		ctx,
		f.forumID,
		title,
		a.URL+"\n\n"+strings.TrimSpace(summary),
		a.TargetName,
	)
	if errors.Is(err, discord.ErrRejected) {
		return request.Response{}, f.fail(ctx, deps, a, fmt.Errorf("post: %w", err))
	}

	if err != nil {
		return request.Response{}, fmt.Errorf("post (may have been posted): %w", err)
	}

	if err := deps.Store.MarkPosted(ctx, a.ID, threadID); err != nil {
		return request.Response{}, fmt.Errorf("mark posted: %w", err)
	}

	deps.Logger.InfoContext(ctx, "article posted", "article_id", a.ID, "url", a.URL, "thread_id", threadID)

	return request.Response{}, nil
}

// fail は、載せられなかった記事を記録し、持ち主に知らせてから、cause を返す。
func (f *Feature) fail(ctx context.Context, deps core.Deps, a store.Article, cause error) error {
	if err := deps.Store.MarkFailed(ctx, a.ID, cause.Error()); err != nil {
		deps.Logger.ErrorContext(ctx, "mark failed", "article_id", a.ID, "error", err)
	}

	msg := fmt.Sprintf("飼い主、届けられなかった。\n%s（%s）\n明日また持ってくる。", a.Title, runes.Truncate(cause.Error(), maxReason))
	if err := deps.Discord.Send(ctx, f.requestID, msg); err != nil {
		deps.Logger.ErrorContext(ctx, "notify failure", "article_id", a.ID, "error", err)
	}

	return cause
}
