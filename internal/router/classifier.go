package router

import (
	"context"
	"fmt"
	"strings"

	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
)

// Replier は会話の履歴から次の返事を作る。
type Replier interface {
	Reply(ctx context.Context, history []agent.Message) (string, error)
}

// LLMClassifier は LLM に feature の説明を読ませて、Request を分類する。
type LLMClassifier struct {
	replier Replier
}

// NewLLMClassifier は replier を使って分類する LLMClassifier を作る。
func NewLLMClassifier(replier Replier) *LLMClassifier {
	return &LLMClassifier{replier: replier}
}

// Classify は req を candidates のどれに回すかを LLM に選ばせ、その名前を返す。
func (c *LLMClassifier) Classify(ctx context.Context, req request.Request, candidates []Candidate) (string, error) {
	reply, err := c.replier.Reply(ctx, []agent.Message{{Role: agent.RoleUser, Text: classifyPrompt(req, candidates)}})
	if err != nil {
		return "", fmt.Errorf("classify: %w", err)
	}

	return strings.TrimSpace(reply), nil
}

// classifyPrompt は分類を頼む文を作る。
func classifyPrompt(req request.Request, candidates []Candidate) string {
	var b strings.Builder

	b.WriteString("次の依頼を、どの処理に回すかを候補から1つ選んでください。\n")
	b.WriteString("候補の名前だけを答えてください。説明や記号は付けないでください。\n\n")
	b.WriteString("候補:\n")

	for _, c := range candidates {
		fmt.Fprintf(&b, "- %s: %s\n", c.Name, c.Description)
	}

	b.WriteString("\n依頼:\n")
	b.WriteString(req.Text)

	return b.String()
}
