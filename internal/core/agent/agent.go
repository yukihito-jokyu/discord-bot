// Package agent は、会話の履歴を z.ai の GLM に渡して返事をもらう。
package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

const (
	// baseURL は z.ai の Anthropic 互換 API の接続先。
	baseURL = "https://api.z.ai/api/anthropic"
	// maxTokens は1回の返事の長さの上限。
	maxTokens = 4096
)

const (
	// RoleUser は人の発言。
	RoleUser Role = iota
	// RoleAssistant は mihari の発言。
	RoleAssistant
)

var (
	// ErrNoUserMessage は、履歴に人の発言が1つもないことを表す。
	ErrNoUserMessage = errors.New("no user message in history")
	// ErrEmptyResponse は、返事に文章が含まれていなかったことを表す。
	ErrEmptyResponse = errors.New("empty response")
)

// Role は発言した側。
type Role int

// Message は会話の中の1つの発言。
type Message struct {
	Role Role
	Text string
}

// Agent は z.ai に会話を渡して返事をもらう。
type Agent struct {
	client anthropic.Client
	model  string
}

// New は、authToken で認証し、model を使う Agent を作る。
func New(authToken, model string) *Agent {
	return &Agent{
		client: anthropic.NewClient(
			option.WithoutEnvironmentDefaults(),
			option.WithBaseURL(baseURL),
			option.WithAuthToken(authToken),
		),
		model: model,
	}
}

// Reply は、古い順に並んだ会話の履歴を渡し、次の返事を返す。
func (a *Agent) Reply(ctx context.Context, history []Message) (string, error) {
	messages := toParams(history)
	if len(messages) == 0 {
		return "", ErrNoUserMessage
	}

	res, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: maxTokens,
		Messages:  messages,
	})
	if err != nil {
		return "", fmt.Errorf("create message: %w", err)
	}

	var b strings.Builder

	for _, block := range res.Content {
		if block.Type == "text" {
			b.WriteString(block.Text)
		}
	}

	if b.Len() == 0 {
		return "", ErrEmptyResponse
	}

	return b.String(), nil
}

// toParams は履歴を API に渡す形に変える。
// API は人の発言から始まることを求めるので、先頭の mihari の発言は捨てる。
// 同じ側の発言が続くときは、1つの発言にまとめる。
func toParams(history []Message) []anthropic.MessageParam {
	var merged []Message

	for _, m := range history {
		if len(merged) == 0 && m.Role != RoleUser {
			continue
		}

		if n := len(merged); n > 0 && merged[n-1].Role == m.Role {
			merged[n-1].Text += "\n\n" + m.Text

			continue
		}

		merged = append(merged, m)
	}

	params := make([]anthropic.MessageParam, 0, len(merged))

	for _, m := range merged {
		block := anthropic.NewTextBlock(m.Text)
		if m.Role == RoleUser {
			params = append(params, anthropic.NewUserMessage(block))
		} else {
			params = append(params, anthropic.NewAssistantMessage(block))
		}
	}

	return params
}
