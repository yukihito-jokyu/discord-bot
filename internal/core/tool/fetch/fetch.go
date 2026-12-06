// Package fetch は fetch_page ツール。Firecrawl でページの本文を Markdown で取る。
package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/yukihito-jokyu/discord-bot/internal/core/runes"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/httpjson"
	"github.com/yukihito-jokyu/discord-bot/internal/core/weburl"
)

const (
	// FirecrawlEndpoint は Firecrawl の1ページ取得の API。
	FirecrawlEndpoint = "https://api.firecrawl.dev/v2/scrape"
	// QuotaName は使用回数を数えるときの名前。
	QuotaName = "firecrawl"
	// urlKey は URL を渡す項目の名前。ツールの入力と Firecrawl の API で同じ名前を使う。
	urlKey = "url"

	// maxChars は LLM に渡す本文の長さの上限（文字数）。
	maxChars = 20000
)

var (
	// errQuota は、今月の無料枠を使い切ったことを表す。
	errQuota = errors.New("firecrawl quota exhausted")
	// errBadURL は、http か https の URL ではないことを表す。
	errBadURL = errors.New("url must be http or https")
	// errFailed は、Firecrawl が取得に失敗したと返したことを表す。
	errFailed = errors.New("firecrawl reported failure")
)

// Quota は月の使用回数を数える（core/tool/quota）。
type Quota interface {
	Take(ctx context.Context, name string) (bool, error)
}

// Tool は fetch_page ツール。
type Tool struct {
	apiKey   string
	endpoint string
	client   *http.Client
	quota    Quota
}

type scrapeResponse struct {
	Success bool       `json:"success"`
	Data    scrapeData `json:"data"`
}

type scrapeData struct {
	Markdown string         `json:"markdown"`
	Metadata scrapeMetadata `json:"metadata"`
}

type scrapeMetadata struct {
	// Title は文字列か、文字列の配列で返る。
	Title json.RawMessage `json:"title"`
}

// New は Firecrawl を使う fetch_page ツールを作る。
func New(apiKey, endpoint string, client *http.Client, quota Quota) *Tool {
	return &Tool{apiKey: apiKey, endpoint: endpoint, client: client, quota: quota}
}

// Name はツールの名前を返す。
func (*Tool) Name() string {
	return "fetch_page"
}

// Description は LLM に読ませる説明を返す。
func (*Tool) Description() string {
	return "URL のページを取りに行き、タイトルと本文（Markdown）を返す。"
}

// Schema は入力の形を返す。
func (*Tool) Schema() tool.Schema {
	return tool.Schema{
		Properties: map[string]any{
			urlKey: map[string]any{"type": "string", "description": "読むページの URL"},
		},
		Required: []string{urlKey},
	}
}

// Run はページを取り、タイトルと本文を返す。本文が長ければ切る。
func (t *Tool) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		URL string `json:"url"`
	}

	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("decode input: %w", err)
	}

	if !weburl.Valid(in.URL) {
		return "", fmt.Errorf("%w: %q", errBadURL, in.URL)
	}

	ok, err := t.quota.Take(ctx, QuotaName)
	if err != nil {
		return "", fmt.Errorf("take quota: %w", err)
	}

	if !ok {
		return "", errQuota
	}

	title, markdown, err := t.scrape(ctx, in.URL)
	if err != nil {
		return "", err
	}

	if cut := runes.Truncate(markdown, maxChars); cut != markdown {
		markdown = cut + "\n\n（長いので、ここで切った）"
	}

	return "タイトル: " + title + "\nURL: " + in.URL + "\n\n" + markdown, nil
}

// scrape は Firecrawl でページのタイトルと本文を取る。
func (t *Tool) scrape(ctx context.Context, pageURL string) (string, string, error) {
	body, err := json.Marshal(map[string]any{
		urlKey:            pageURL,
		"formats":         []string{"markdown"},
		"onlyMainContent": true,
	})
	if err != nil {
		return "", "", fmt.Errorf("encode scrape request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("create scrape request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.apiKey)

	var out scrapeResponse
	if err := httpjson.Do(t.client, req, &out); err != nil {
		return "", "", fmt.Errorf("scrape: %w", err)
	}

	if !out.Success {
		return "", "", errFailed
	}

	return titleOf(out.Data.Metadata.Title), out.Data.Markdown, nil
}

// titleOf は、文字列か文字列の配列で返るタイトルを1つの文字列にする。
func titleOf(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}

	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return strings.Join(list, " / ")
	}

	return ""
}
