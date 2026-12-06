// Package register は、追う対象の登録の相談に乗る feature。
// 依頼から追いたいものを汲み取り、巡回するページを探して見せ、持ち主の OK が出たら登録する。
package register

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/core/persona"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/core/thread"
)

// failedReply は返事を作れなかったときに返す言葉。
const failedReply = "ふぁ…探してる途中で止まっちゃった。もう一回言って。"

//go:embed prompt.md
var prompt string

// Feature は追う対象の登録の相談に乗る feature。
type Feature struct{}

// New は登録の相談に乗る feature を作る。
func New() *Feature {
	return &Feature{}
}

// Name は feature の名前を返す。
func (*Feature) Name() string {
	return "register"
}

// Description は振り分けで LLM に読ませる説明を返す。
func (*Feature) Description() string {
	return "追いたい情報（製品の更新、ブログなど）を汲み取り、毎朝巡回するサイトを探して登録する。追っている対象を見せる。"
}

// Handle は登録の相談に答える。
// 普通のチャンネルなら、その書き込みからスレッドを作る。スレッド1つが、登録の相談1つ。
func (*Feature) Handle(ctx context.Context, req request.Request, deps core.Deps) (request.Response, error) {
	threadID, history, err := thread.Open(ctx, deps.Discord, req)
	if err != nil {
		return request.Response{}, fmt.Errorf("open thread: %w", err)
	}

	return thread.Answer(ctx, deps, threadID, agent.Session{
		System:  persona.With(prompt),
		History: history,
		Tools:   deps.Tools.Select([]string{"web_search", "fetch_page", "preview_feed", "add_target", "list_targets"}),
	}, failedReply), nil
}
