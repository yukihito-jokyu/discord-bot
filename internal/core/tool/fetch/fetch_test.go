package fetch_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/fetch"
)

type fakeQuota struct {
	allowed bool
}

func (q fakeQuota) Take(context.Context, string) (bool, error) {
	return q.allowed, nil
}

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		response  string
		wantTitle string
	}{
		{
			name:      "タイトルが文字列",
			response:  `{"success":true,"data":{"markdown":"# Body","metadata":{"title":"Hello"}}}`,
			wantTitle: "タイトル: Hello",
		},
		{
			name:      "タイトルが配列",
			response:  `{"success":true,"data":{"markdown":"# Body","metadata":{"title":["A","B"]}}}`,
			wantTitle: "タイトル: A / B",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := newServer(t, tt.response)

			tool := fetch.New("key", server.URL, server.Client(), fakeQuota{allowed: true})

			got, err := tool.Run(t.Context(), []byte(`{"url":"https://example.com/a"}`))
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if !strings.Contains(got, tt.wantTitle) || !strings.Contains(got, "# Body") {
				t.Errorf("Run() = %q", got)
			}
		})
	}
}

func TestRunRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		allowed bool
	}{
		{name: "http でない URL", input: `{"url":"file:///etc/passwd"}`, allowed: true},
		{name: "無料枠を使い切った", input: `{"url":"https://example.com"}`, allowed: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tool := fetch.New("key", "http://127.0.0.1:0", http.DefaultClient, fakeQuota{allowed: tt.allowed})

			if _, err := tool.Run(t.Context(), []byte(tt.input)); err == nil {
				t.Error("Run() error = nil, want an error")
			}
		})
	}
}

// newServer は、Firecrawl への頼み方を確かめてから response を返す偽の API。
func newServer(t *testing.T, response string) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}

		if got := r.Header.Get("Authorization"); got != "Bearer key" {
			t.Errorf("Authorization = %q", got)
		}

		if !strings.Contains(string(body), `"formats":["markdown"]`) {
			t.Errorf("request = %s", body)
		}

		if _, err := io.WriteString(w, response); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	return server
}
