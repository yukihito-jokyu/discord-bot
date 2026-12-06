// Package agent は、会話の履歴を z.ai の GLM に渡し、ツールを使わせながら返事をもらう。
// Anthropic 公式の Agent SDK には Go 版がないので、エージェントループは自前で書く。
package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
)

const (
	// baseURL は z.ai の Anthropic 互換 API の接続先。
	baseURL = "https://api.z.ai/api/anthropic"
	// maxTokens は1回の返事の長さの上限。
	maxTokens = 4096
	// maxTurns は、ツールを使って LLM とやりとりする回数の上限。
	maxTurns = 10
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
	// ErrTooManyTurns は、ツールのやりとりが上限の回数を超えたことを表す。
	ErrTooManyTurns = errors.New("too many tool turns")
)

// Role は発言した側。
type Role int

// Message は会話の中の1つの発言。
type Message struct {
	Role Role
	Text string
}

// ContentFilter は、ツールが外から持ってきた内容（記事の本文・検索結果）を LLM に渡す前に通す。
type ContentFilter interface {
	Filter(ctx context.Context, source, content string) string
}

// Session は1回のエージェントループに渡すもの。
type Session struct {
	// System は LLM への指示。
	System string
	// History は古い順に並んだ会話の履歴。
	History []Message
	// Tools は、この回に使わせてよいツール。
	Tools []tool.Tool
	// Filter はツールの結果を通すもの。nil なら通さない。
	Filter ContentFilter
}

// Agent は z.ai に会話を渡して返事をもらう。
type Agent struct {
	client anthropic.Client
	model  string
}

// New は、authToken で認証し、model を使う Agent を作る。opts は接続先の差し替え（テスト）に使う。
func New(authToken, model string, opts ...option.RequestOption) *Agent {
	all := append([]option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		option.WithBaseURL(baseURL),
		option.WithAuthToken(authToken),
	}, opts...)

	return &Agent{
		client: anthropic.NewClient(all...),
		model:  model,
	}
}

// Reply は、古い順に並んだ会話の履歴を渡し、ツールを使わずに次の返事を返す。
func (a *Agent) Reply(ctx context.Context, history []Message) (string, error) {
	return a.Run(ctx, Session{History: history})
}

// Run は、LLM がツールを使い終えるまでやりとりを続け、最後の返事を返す。
func (a *Agent) Run(ctx context.Context, s Session) (string, error) {
	messages := toParams(s.History)
	if len(messages) == 0 {
		return "", ErrNoUserMessage
	}

	params := anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: maxTokens,
		Tools:     toToolParams(s.Tools),
	}
	if s.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: s.System}}
	}

	for range maxTurns {
		params.Messages = messages

		res, err := a.client.Messages.New(ctx, params)
		if err != nil {
			return "", fmt.Errorf("create message: %w", err)
		}

		if res.StopReason != anthropic.StopReasonToolUse {
			return textOf(res)
		}

		messages = append(messages, res.ToParam(), anthropic.NewUserMessage(runTools(ctx, res, s)...))
	}

	return "", ErrTooManyTurns
}

// runTools は、返事の中で LLM が頼んだツールを動かし、その結果を返す。
func runTools(ctx context.Context, res *anthropic.Message, s Session) []anthropic.ContentBlockParamUnion {
	results := make([]anthropic.ContentBlockParamUnion, 0, len(res.Content))

	for _, block := range res.Content {
		if block.Type != "tool_use" {
			continue
		}

		use := block.AsToolUse()

		out, err := runTool(ctx, s.Tools, use)
		if err != nil {
			// エラーの文にも、外部の API の返事が入ることがあるので、結果と同じように Filter に通す。
			out = err.Error()
		}

		if s.Filter != nil {
			out = s.Filter.Filter(ctx, use.Name, out)
		}

		results = append(results, anthropic.NewToolResultBlock(use.ID, out, err != nil))
	}

	return results
}

// runTool は use が頼んだツールを探して動かす。許されていないツールは動かさない。
func runTool(ctx context.Context, tools []tool.Tool, use anthropic.ToolUseBlock) (string, error) {
	for _, t := range tools {
		if t.Name() != use.Name {
			continue
		}

		out, err := t.Run(ctx, use.Input)
		if err != nil {
			return "", fmt.Errorf("run tool %s: %w", use.Name, err)
		}

		return out, nil
	}

	return "", fmt.Errorf("%w: %s", errUnknownTool, use.Name)
}

// errUnknownTool は、許されていないツールを LLM が頼んだことを表す。
var errUnknownTool = errors.New("unknown tool")

// textOf は返事の中の文章をつなげて返す。
func textOf(res *anthropic.Message) (string, error) {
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

// toToolParams はツールを API に渡す形に変える。
func toToolParams(tools []tool.Tool) []anthropic.ToolUnionParam {
	params := make([]anthropic.ToolUnionParam, 0, len(tools))

	for _, t := range tools {
		schema := t.Schema()
		params = append(params, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
			Name:        t.Name(),
			Description: anthropic.String(t.Description()),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: schema.Properties,
				Required:   schema.Required,
			},
		}})
	}

	return params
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
