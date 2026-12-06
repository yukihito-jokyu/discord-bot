// Package search は web_search ツール。Exa → Brave → Tavily の順に使い、
// 今月の無料枠が切れたら（または失敗したら）次のサービスに回す。
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
)

const (
	// numResults は1回の検索で取る件数。
	numResults = 5
	// queryKey は検索の言葉を渡す項目の名前。ツールの入力と、Exa・Tavily の API で同じ名前を使う。
	queryKey = "query"
)

var (
	// errNoProvider は、使える検索サービスが1つもなかったことを表す。
	errNoProvider = errors.New("no search provider available")
	// errEmptyQuery は、検索の言葉が空だったことを表す。
	errEmptyQuery = errors.New("empty query")
)

// Result は検索結果の1件。
type Result struct {
	Title     string
	URL       string
	Snippet   string
	Published string
}

// Provider は検索サービス。
type Provider interface {
	// Name はサービスの名前。使用回数を数えるときにも使う。
	Name() string
	Search(ctx context.Context, query string, n int) ([]Result, error)
}

// Quota は月の使用回数を数える（core/tool/quota）。
type Quota interface {
	Take(ctx context.Context, name string) (bool, error)
}

// Tool は web_search ツール。
type Tool struct {
	providers []Provider
	quota     Quota
	logger    *slog.Logger
}

// New は providers を前から順に使う web_search ツールを作る。
func New(quota Quota, logger *slog.Logger, providers ...Provider) *Tool {
	return &Tool{providers: providers, quota: quota, logger: logger}
}

// Name はツールの名前を返す。
func (*Tool) Name() string {
	return "web_search"
}

// Description は LLM に読ませる説明を返す。
func (*Tool) Description() string {
	return "Web を検索し、ページのタイトル・URL・概要を返す。本文が要るときは fetch_page で読む。"
}

// Schema は入力の形を返す。
func (*Tool) Schema() tool.Schema {
	return tool.Schema{
		Properties: map[string]any{
			queryKey: map[string]any{"type": "string", "description": "検索する言葉"},
		},
		Required: []string{queryKey},
	}
}

// Run は検索して、結果を LLM に読ませる文にして返す。
func (t *Tool) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Query string `json:"query"`
	}

	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("decode input: %w", err)
	}

	if strings.TrimSpace(in.Query) == "" {
		return "", errEmptyQuery
	}

	results, err := t.search(ctx, in.Query)
	if err != nil {
		return "", err
	}

	return format(results), nil
}

// search は、無料枠が残っていて失敗しないサービスが見つかるまで、前から順に試す。
func (t *Tool) search(ctx context.Context, query string) ([]Result, error) {
	for _, p := range t.providers {
		ok, err := t.quota.Take(ctx, p.Name())
		if err != nil {
			t.logger.WarnContext(ctx, "take search quota", "provider", p.Name(), "error", err)

			continue
		}

		if !ok {
			t.logger.InfoContext(ctx, "search quota exhausted", "provider", p.Name())

			continue
		}

		results, err := p.Search(ctx, query, numResults)
		if err != nil {
			t.logger.WarnContext(ctx, "search", "provider", p.Name(), "error", err)

			continue
		}

		return results, nil
	}

	return nil, errNoProvider
}

// format は検索結果を LLM に読ませる文にする。
func format(results []Result) string {
	if len(results) == 0 {
		return "見つからなかった。"
	}

	var b strings.Builder

	for i, r := range results {
		fmt.Fprintf(&b, "%d. %s\n%s\n", i+1, r.Title, r.URL)

		if r.Published != "" {
			fmt.Fprintf(&b, "公開: %s\n", r.Published)
		}

		if r.Snippet != "" {
			fmt.Fprintf(&b, "%s\n", r.Snippet)
		}

		b.WriteString("\n")
	}

	return strings.TrimSpace(b.String())
}
