package search_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/search"
)

var errProvider = errors.New("provider failed")

type fakeQuota struct {
	exhausted map[string]bool
	taken     []string
}

func (q *fakeQuota) Take(_ context.Context, name string) (bool, error) {
	q.taken = append(q.taken, name)

	return !q.exhausted[name], nil
}

type fakeProvider struct {
	name    string
	results []search.Result
	err     error
}

func (p *fakeProvider) Name() string { return p.name }

func (p *fakeProvider) Search(context.Context, string, int) ([]search.Result, error) {
	return p.results, p.err
}

func TestRunFallsBack(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		exhausted map[string]bool
		exaErr    error
		want      string
		wantTaken []string
	}{
		{
			name:      "Exa が使えれば Exa",
			want:      "exa result",
			wantTaken: []string{"exa"},
		},
		{
			name:      "Exa の無料枠が切れたら Brave",
			exhausted: map[string]bool{"exa": true},
			want:      "brave result",
			wantTaken: []string{"exa", "brave"},
		},
		{
			name:      "Exa が失敗したら Brave",
			exaErr:    errProvider,
			want:      "brave result",
			wantTaken: []string{"exa", "brave"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			q := &fakeQuota{exhausted: tt.exhausted}
			tool := search.New(q, slog.New(slog.DiscardHandler),
				&fakeProvider{name: "exa", results: []search.Result{{Title: "exa result"}}, err: tt.exaErr},
				&fakeProvider{name: "brave", results: []search.Result{{Title: "brave result"}}},
			)

			got, err := tool.Run(t.Context(), []byte(`{"query":"go"}`))
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if !strings.Contains(got, tt.want) {
				t.Errorf("Run() = %q, want it to contain %q", got, tt.want)
			}

			if strings.Join(q.taken, ",") != strings.Join(tt.wantTaken, ",") {
				t.Errorf("taken = %v, want %v", q.taken, tt.wantTaken)
			}
		})
	}
}

func TestRunNoProvider(t *testing.T) {
	t.Parallel()

	q := &fakeQuota{exhausted: map[string]bool{"exa": true}}
	tool := search.New(q, slog.New(slog.DiscardHandler), &fakeProvider{name: "exa"})

	if _, err := tool.Run(t.Context(), []byte(`{"query":"go"}`)); err == nil {
		t.Error("Run() error = nil, want an error when no provider is available")
	}
}

func TestProviders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		response   string
		newFn      func(endpoint string, client *http.Client) search.Provider
		wantHeader [2]string
		wantMethod string
		wantInReq  string
		want       search.Result
	}{
		{
			name:     "Exa",
			response: `{"results":[{"title":"T","url":"https://u","publishedDate":"2026-12-01"}]}`,
			newFn: func(endpoint string, client *http.Client) search.Provider {
				return search.NewExa("key", endpoint, client)
			},
			wantHeader: [2]string{"X-Api-Key", "key"},
			wantMethod: http.MethodPost,
			wantInReq:  `"numResults":5`,
			want:       search.Result{Title: "T", URL: "https://u", Published: "2026-12-01"},
		},
		{
			name:     "Brave",
			response: `{"web":{"results":[{"title":"T","url":"https://u","description":"D"}]}}`,
			newFn: func(endpoint string, client *http.Client) search.Provider {
				return search.NewBrave("key", endpoint, client)
			},
			wantHeader: [2]string{"X-Subscription-Token", "key"},
			wantMethod: http.MethodGet,
			wantInReq:  "count=5",
			want:       search.Result{Title: "T", URL: "https://u", Snippet: "D"},
		},
		{
			name:     "Tavily",
			response: `{"results":[{"title":"T","url":"https://u","content":"C"}]}`,
			newFn: func(endpoint string, client *http.Client) search.Provider {
				return search.NewTavily("key", endpoint, client)
			},
			wantHeader: [2]string{"Authorization", "Bearer key"},
			wantMethod: http.MethodPost,
			wantInReq:  `"max_results":5`,
			want:       search.Result{Title: "T", URL: "https://u", Snippet: "C"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := newServer(t, tt.wantMethod, tt.wantHeader, tt.wantInReq, tt.response)

			got, err := tt.newFn(server.URL, server.Client()).Search(t.Context(), "go", 5)
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}

			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("Search() = %+v, want [%+v]", got, tt.want)
			}
		})
	}
}

// newServer は、頼み方（メソッド・ヘッダー・中身）を確かめてから response を返す偽の API。
func newServer(t *testing.T, method string, header [2]string, inReq, response string) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}

		if r.Method != method {
			t.Errorf("method = %s, want %s", r.Method, method)
		}

		if got := r.Header.Get(header[0]); got != header[1] {
			t.Errorf("header %s = %q, want %q", header[0], got, header[1])
		}

		if !strings.Contains(string(body)+r.URL.RawQuery, inReq) {
			t.Errorf("request does not contain %q: %s %s", inReq, r.URL.RawQuery, body)
		}

		if _, err := io.WriteString(w, response); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	return server
}
