package feed_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yukihito-jokyu/discord-bot/internal/core/feed"
)

const atomFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <title>v1.0</title>
    <link rel="alternate" type="text/html" href="https://example.com/releases/v1.0"/>
    <updated>2026-11-01T00:00:00Z</updated>
  </entry>
  <entry>
    <title>v1.1 &amp; more</title>
    <link rel="alternate" type="text/html" href="https://example.com/releases/v1.1"/>
    <updated>2026-11-02T00:00:00Z</updated>
  </entry>
</feed>`

const rssFeed = `<?xml version="1.0"?>
<rss version="2.0"><channel>
  <item><title><![CDATA[<b>New</b> post]]></title><link>https://example.com/new</link>
    <pubDate>Tue, 01 Dec 2026 10:00:00 +0000</pubDate></item>
  <item><title>Old post</title><link>https://example.com/old</link>
    <pubDate>Mon, 30 Nov 2026 10:00:00 +0000</pubDate></item>
</channel></rss>`

const listPage = `<html><body>
  <a href="/news/second">Second &amp; news</a>
  <a href="/news">All news</a>
  <a href="https://example.com/news/first?ref=top">First</a>
  <a href="/news/second">Second again</a>
  <a href="/news/third"><span></span></a>
</body></html>`

func TestParseFeed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		body  string
		want  []string
		title string
	}{
		{
			name:  "Atom は日付の新しい順に並べ直す",
			body:  atomFeed,
			want:  []string{"https://example.com/releases/v1.1", "https://example.com/releases/v1.0"},
			title: "v1.1 & more",
		},
		{
			name:  "RSS のタイトルはタグを除く",
			body:  rssFeed,
			want:  []string{"https://example.com/new", "https://example.com/old"},
			title: "New post",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if !feed.IsFeed(tt.body) {
				t.Fatal("IsFeed() = false, want true")
			}

			items, err := feed.ParseFeed(tt.body)
			if err != nil {
				t.Fatalf("ParseFeed() error = %v", err)
			}

			if got := urls(items); !equal(got, tt.want) {
				t.Fatalf("urls = %v, want %v", got, tt.want)
			}

			if items[0].Title != tt.title {
				t.Errorf("title = %q, want %q", items[0].Title, tt.title)
			}
		})
	}
}

func TestParsePage(t *testing.T) {
	t.Parallel()

	if feed.IsFeed(listPage) {
		t.Fatal("IsFeed(page) = true, want false")
	}

	items, err := feed.ParsePage(listPage, "https://example.com/news", `^https://example\.com/news/[^/?#]+$`)
	if err != nil {
		t.Fatalf("ParsePage() error = %v", err)
	}

	want := []string{"https://example.com/news/second", "https://example.com/news/third"}
	if got := urls(items); !equal(got, want) {
		t.Errorf("urls = %v, want %v", got, want)
	}

	if items[0].Title != "Second & news" || items[1].Title != "https://example.com/news/third" {
		t.Errorf("titles = %q, %q", items[0].Title, items[1].Title)
	}

	if _, err := feed.ParsePage(listPage, "https://example.com/", ""); !errors.Is(err, feed.ErrNoPattern) {
		t.Errorf("ParsePage(no pattern) error = %v, want ErrNoPattern", err)
	}
}

func TestPreview(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/feed", func(w http.ResponseWriter, _ *http.Request) { writeBody(t, w, atomFeed) })
	mux.HandleFunc("/news", func(w http.ResponseWriter, _ *http.Request) { writeBody(t, w, listPage) })

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	r := feed.NewReader(server.Client())

	typ, items, err := r.Preview(t.Context(), server.URL+"/feed", "")
	if err != nil || typ != feed.TypeRSS || len(items) != 2 {
		t.Errorf("Preview(feed) = %s, %d items, %v", typ, len(items), err)
	}

	typ, _, err = r.Preview(t.Context(), server.URL+"/news", "")
	if typ != feed.TypePage || !errors.Is(err, feed.ErrNoPattern) {
		t.Errorf("Preview(page without pattern) = %s, %v", typ, err)
	}

	items, err = r.Read(t.Context(), server.URL+"/news", feed.TypePage, `/news/[a-z]+$`)
	if err != nil || len(items) != 2 {
		t.Errorf("Read(page) = %d items, %v", len(items), err)
	}

	if _, err := r.Read(t.Context(), server.URL+"/news", feed.TypePage, `/nothing$`); !errors.Is(err, feed.ErrNoItems) {
		t.Errorf("Read(page without matches) error = %v, want ErrNoItems", err)
	}
}

func writeBody(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()

	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("write: %v", err)
	}
}

func urls(items []feed.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.URL)
	}

	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}
