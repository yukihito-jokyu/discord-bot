// Package thread は、Discord のスレッドでの会話を agent に渡す形にする。
// 普通のチャンネルでのメンションなら、その発言からスレッドを作り、スレッドの中なら、その履歴を読む。
package thread

import (
	"context"
	"fmt"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/core/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
)

// Open は返事を書くスレッドの ID と、agent に渡す会話の履歴を返す。
// 履歴には、mihari の発言と、req を送った人（持ち主の確認と入力の確認を通った人）の発言だけを入れる。
// mihari の発言は mihari の発言として、req を送った人の発言は「名前: 本文」として渡す。
func Open(ctx context.Context, d *discord.Client, req request.Request) (string, []agent.Message, error) {
	if req.ParentID != "" {
		posts, err := d.ThreadHistory(ctx, req.GuildID, req.ChannelID, req.Author.ID)
		if err != nil {
			return "", nil, fmt.Errorf("read thread history: %w", err)
		}

		history := make([]agent.Message, 0, len(posts))

		for _, p := range posts {
			if p.FromBot {
				history = append(history, agent.Message{Role: agent.RoleAssistant, Text: p.Text})
			} else {
				history = append(history, agent.Message{Role: agent.RoleUser, Text: withName(p.AuthorName, p.Text)})
			}
		}

		return req.ChannelID, history, nil
	}

	threadID, err := d.StartThread(ctx, req.ChannelID, req.MessageID, req.Text)
	if err != nil {
		return "", nil, fmt.Errorf("start thread: %w", err)
	}

	return threadID, []agent.Message{{Role: agent.RoleUser, Text: withName(req.Author.Name, req.Text)}}, nil
}

// Answer は threadID に「入力中」を出してから、s で返事を作る。作れなければ failedReply を返す。
// ツールの結果は guard で確かめてから LLM に渡す。
func Answer(
	ctx context.Context,
	deps core.Deps,
	threadID string,
	s agent.Session,
	failedReply string,
) request.Response {
	if err := deps.Discord.Typing(ctx, threadID); err != nil {
		deps.Logger.WarnContext(ctx, "send typing", "error", err)
	}

	s.Filter = deps.Guard

	reply, err := deps.Agent.Run(ctx, s)
	if err != nil {
		deps.Logger.ErrorContext(ctx, "create reply", "error", err)

		reply = failedReply
	}

	return request.Response{ChannelID: threadID, Text: reply}
}

// withName は発言の頭に話し手の名前を付ける。
func withName(name, text string) string {
	return name + ": " + text
}
