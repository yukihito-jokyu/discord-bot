// Package ask は、ほかの feature に当たらない質問に答える受け皿の feature。
package ask

import (
	"context"
	"fmt"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/core/persona"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/core/thread"
)

// failedReply は返事を作れなかったときに返す言葉。
const failedReply = "…うまく答えられなかった。"

// Feature は質問に答える feature。
type Feature struct{}

// New は質問に答える feature を作る。
func New() *Feature {
	return &Feature{}
}

// Name は feature の名前を返す。
func (*Feature) Name() string {
	return "ask"
}

// Description は振り分けで LLM に読ませる説明を返す。
func (*Feature) Description() string {
	return "ほかのどれにも当たらない質問や雑談に答える。"
}

// Handle は質問に答える。
// スレッドの中ならそのスレッドの履歴を踏まえて答え、普通のチャンネルならスレッドを作ってそこに答える。
// ツールは使わない。
func (*Feature) Handle(ctx context.Context, req request.Request, deps core.Deps) (request.Response, error) {
	threadID, history, err := thread.Open(ctx, deps.Discord, req)
	if err != nil {
		return request.Response{}, fmt.Errorf("open thread: %w", err)
	}

	return thread.Answer(ctx, deps, threadID, agent.Session{System: persona.Prompt, History: history}, failedReply), nil
}
