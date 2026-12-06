// Package askarticle は、フォーラムのスレッドで、そのスレッドの記事についての頼みに答える feature。
// 記事と関係ない頼みは断る。1回のメンションに1回答える。
package askarticle

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/core/persona"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/core/thread"
	"github.com/yukihito-jokyu/discord-bot/internal/core/weburl"
)

const (
	// noURLReply は、スレッドに記事の URL が見つからないときに返す言葉。
	noURLReply = "飼い主、このスレッド、記事のURLが見つからない。"
	// failedReply は返事を作れなかったときに返す言葉。
	failedReply = "ふぁ…読んでる途中で止まっちゃった。もう一回言って。"
)

//go:embed prompt.md
var prompt string

// Feature は記事についての頼みに答える feature。
type Feature struct{}

// New は記事についての頼みに答える feature を作る。
func New() *Feature {
	return &Feature{}
}

// Name は feature の名前を返す。
func (*Feature) Name() string {
	return "askarticle"
}

// Handle は、スレッドの最初の投稿（「URL\n\n要約」）から記事を見つけ、頼みに答える。
// ツールは記事を読むことだけを許す。
func (*Feature) Handle(ctx context.Context, req request.Request, deps core.Deps) (request.Response, error) {
	title, starter, err := deps.Discord.ThreadStarter(ctx, req.ChannelID)
	if err != nil {
		return request.Response{}, fmt.Errorf("get thread starter: %w", err)
	}

	firstLine, _, _ := strings.Cut(strings.TrimSpace(starter), "\n")
	articleURL := strings.TrimSpace(firstLine)

	if !weburl.Valid(articleURL) {
		return request.Response{ChannelID: req.ChannelID, Text: noURLReply}, nil
	}

	text := deps.Guard.Article(ctx, title, articleURL) + "\n\n持ち主の頼み:\n" + req.Text

	return thread.Answer(ctx, deps, req.ChannelID, agent.Session{
		System:  persona.With(prompt),
		History: []agent.Message{{Role: agent.RoleUser, Text: text}},
		Tools:   deps.Tools.Select([]string{"fetch_page"}),
	}, failedReply), nil
}
