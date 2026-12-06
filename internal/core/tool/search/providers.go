package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/httpjson"
)

const (
	// ExaEndpoint は Exa の検索の API。
	ExaEndpoint = "https://api.exa.ai/search"
	// BraveEndpoint は Brave の Web 検索の API。
	BraveEndpoint = "https://api.search.brave.com/res/v1/web/search"
	// TavilyEndpoint は Tavily の検索の API。
	TavilyEndpoint = "https://api.tavily.com/search"
)

type exaResponse struct {
	Results []exaResult `json:"results"`
}

type exaResult struct {
	Title         string `json:"title"`
	URL           string `json:"url"`
	PublishedDate string `json:"publishedDate"`
}

type braveResponse struct {
	Web braveWeb `json:"web"`
}

type braveWeb struct {
	Results []braveResult `json:"results"`
}

type braveResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

type tavilyResponse struct {
	Results []tavilyResult `json:"results"`
}

type tavilyResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Content string `json:"content"`
}

// Exa は Exa の検索。
type Exa struct {
	apiKey   string
	endpoint string
	client   *http.Client
}

// NewExa は Exa の検索を作る。
func NewExa(apiKey, endpoint string, client *http.Client) *Exa {
	return &Exa{apiKey: apiKey, endpoint: endpoint, client: client}
}

// Name はサービスの名前を返す。
func (*Exa) Name() string {
	return "exa"
}

// Search は query で検索する。本文などの追加の取得はしない。
func (e *Exa) Search(ctx context.Context, query string, n int) ([]Result, error) {
	body, err := json.Marshal(map[string]any{queryKey: query, "numResults": n})
	if err != nil {
		return nil, fmt.Errorf("encode exa request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create exa request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", e.apiKey)

	var res exaResponse

	if err := httpjson.Do(e.client, req, &res); err != nil {
		return nil, fmt.Errorf("exa: %w", err)
	}

	results := make([]Result, 0, len(res.Results))
	for _, r := range res.Results {
		results = append(results, Result{Title: r.Title, URL: r.URL, Published: r.PublishedDate})
	}

	return results, nil
}

// Brave は Brave の Web 検索。
type Brave struct {
	apiKey   string
	endpoint string
	client   *http.Client
}

// NewBrave は Brave の Web 検索を作る。
func NewBrave(apiKey, endpoint string, client *http.Client) *Brave {
	return &Brave{apiKey: apiKey, endpoint: endpoint, client: client}
}

// Name はサービスの名前を返す。
func (*Brave) Name() string {
	return "brave"
}

// Search は query で検索する。
func (b *Brave) Search(ctx context.Context, query string, n int) ([]Result, error) {
	q := url.Values{}
	q.Set("q", query)
	q.Set("count", strconv.Itoa(n))
	q.Set("text_decorations", "false")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.endpoint+"?"+q.Encode(), http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("create brave request: %w", err)
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", b.apiKey)

	var res braveResponse

	if err := httpjson.Do(b.client, req, &res); err != nil {
		return nil, fmt.Errorf("brave: %w", err)
	}

	results := make([]Result, 0, len(res.Web.Results))
	for _, r := range res.Web.Results {
		results = append(results, Result{Title: r.Title, URL: r.URL, Snippet: r.Description})
	}

	return results, nil
}

// Tavily は Tavily の検索。
type Tavily struct {
	apiKey   string
	endpoint string
	client   *http.Client
}

// NewTavily は Tavily の検索を作る。
func NewTavily(apiKey, endpoint string, client *http.Client) *Tavily {
	return &Tavily{apiKey: apiKey, endpoint: endpoint, client: client}
}

// Name はサービスの名前を返す。
func (*Tavily) Name() string {
	return "tavily"
}

// Search は query で検索する（search_depth は basic で、1回 1 クレジット）。
func (t *Tavily) Search(ctx context.Context, query string, n int) ([]Result, error) {
	body, err := json.Marshal(map[string]any{queryKey: query, "max_results": n, "search_depth": "basic"})
	if err != nil {
		return nil, fmt.Errorf("encode tavily request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create tavily request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.apiKey)

	var res tavilyResponse

	if err := httpjson.Do(t.client, req, &res); err != nil {
		return nil, fmt.Errorf("tavily: %w", err)
	}

	results := make([]Result, 0, len(res.Results))
	for _, r := range res.Results {
		results = append(results, Result{Title: r.Title, URL: r.URL, Snippet: r.Content})
	}

	return results, nil
}
