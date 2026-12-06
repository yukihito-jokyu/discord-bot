package digest

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/bwmarrin/discordgo"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	corediscord "github.com/yukihito-jokyu/discord-bot/internal/core/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/core/guard"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store/storetest"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
)

const summaryResponse = `{"id":"m","type":"message","role":"assistant","model":"m",
"content":[{"type":"text","text":"no"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`

var errConnection = errors.New("connection reset by peer")

// fakeDiscord は Discord の REST の偽物。フォーラムへの投稿には post を返し、投稿の回数を数える。
type fakeDiscord struct {
	post  func() (*http.Response, error)
	posts atomic.Int32
}

func (d *fakeDiscord) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/threads") {
		d.posts.Add(1)

		return d.post()
	}

	body := `{"id":"x","type":15,"available_tags":[{"id":"tag","name":"T"}]}`

	return jsonResponse(r, http.StatusOK, body), nil
}

func TestHandle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		post       func() (*http.Response, error)
		wantStatus string
		wantPosts  int32
	}{
		{
			name: "載せたら posted にする",
			post: func() (*http.Response, error) {
				return jsonResponse(nil, http.StatusCreated, `{"id":"thread","type":11}`), nil
			},
			wantStatus: store.StatusPosted,
			wantPosts:  1,
		},
		{
			name: "Discord が断ったら failed にして、翌日載せ直す",
			post: func() (*http.Response, error) {
				return jsonResponse(nil, http.StatusForbidden, `{"message":"Missing Access","code":50001}`), nil
			},
			wantStatus: store.StatusFailed,
			wantPosts:  1,
		},
		{
			name:       "載ったか分からないときは posting のまま残し、載せ直さない",
			post:       func() (*http.Response, error) { return nil, errConnection },
			wantStatus: store.StatusPosting,
			wantPosts:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			st, id := newArticle(t)
			d := &fakeDiscord{post: tt.post}
			handleTwice(t, deps(t, st, d), id)

			a, err := st.GetArticle(t.Context(), id)
			if err != nil {
				t.Fatalf("GetArticle() error = %v", err)
			}

			if a.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", a.Status, tt.wantStatus)
			}

			if got := d.posts.Load(); got != tt.wantPosts {
				t.Errorf("forum posts = %d, want %d", got, tt.wantPosts)
			}
		})
	}
}

// handleTwice は、同じ記事を2回 Handle に渡す（bot の起動し直しで、もう一度届いたときと同じ）。
func handleTwice(t *testing.T, d core.Deps, id string) {
	t.Helper()

	f := New("forum", "request")
	req := request.Request{Source: request.SourceArticle, ArticleID: id}

	for range 2 {
		if _, err := f.Handle(t.Context(), req, d); err != nil {
			t.Logf("Handle() error = %v", err)
		}
	}
}

// newArticle は、手元の PostgreSQL に StatusNew の記事を1件置き、その Store と記事の ID を返す。
func newArticle(t *testing.T) (*store.Store, string) {
	t.Helper()

	st := storetest.New(t)

	a := store.Article{TargetID: "t", TargetName: "T", URL: "https://example.com/a", Title: "A"}
	if err := st.AddArticle(t.Context(), a); err != nil {
		t.Fatalf("AddArticle() error = %v", err)
	}

	return st, store.ArticleID(a.TargetID, a.URL)
}

// deps は、偽の z.ai（要約も判定も "no" と答える）と偽の Discord を使う Deps を作る。
func deps(t *testing.T, st *store.Store, d *fakeDiscord) core.Deps {
	t.Helper()

	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if _, err := io.WriteString(w, summaryResponse); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(llm.Close)

	session, err := discordgo.New("Bot token")
	if err != nil {
		t.Fatalf("discordgo.New() error = %v", err)
	}

	session.Client = &http.Client{Transport: d}
	session.MaxRestRetries = 0

	logger := slog.New(slog.DiscardHandler)
	a := agent.New("token", "m", option.WithBaseURL(llm.URL), option.WithMaxRetries(0))

	return core.Deps{
		Agent:   a,
		Discord: corediscord.New(session, logger),
		Guard:   guard.New(a, logger),
		Store:   st,
		Tools:   tool.NewRegistry(),
		Logger:  logger,
	}
}

func jsonResponse(r *http.Request, code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}
