// Package feed は、追う対象のページ（RSS・Atom か、記事の一覧のページ）を取り、記事を新しい順に並べて返す。
// 巡回（patrol）と、登録の前の確認（preview_feed ツール）の両方から使う。
package feed

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core/runes"
)

const (
	// TypeRSS は RSS か Atom のフィード。
	TypeRSS = "rss"
	// TypePage は記事の一覧のページ。
	TypePage = "page"

	// userAgent は、ページを取るときに名乗る名前。
	userAgent = "Mozilla/5.0 (compatible; feed-reader)"
	// maxBody は読むページの大きさの上限。
	maxBody = 10 << 20
	// maxTitle は記事のタイトルの文字数の上限。
	maxTitle = 200
)

var (
	// ErrNoItems は、ページから記事が1件も取れなかったことを表す。
	ErrNoItems = errors.New("no articles found")
	// ErrNoPattern は、一覧のページなのに link_pattern がないことを表す。
	ErrNoPattern = errors.New("link_pattern is required for a page")
	// errStatus は、ページが成功以外の状態を返したことを表す。
	errStatus = errors.New("unexpected status")
	// errUnknownType は、type が rss でも page でもないことを表す。
	errUnknownType = errors.New("unknown type")

	feedHead = regexp.MustCompile(`^\s*(<\?xml[^>]*>\s*)?(<!--[\s\S]*?-->\s*)*<(rss|feed|rdf:RDF)[\s>]`)
	anchor   = regexp.MustCompile(`(?i)<a\s[^>]*href=["']([^"'#]+)[^"']*["'][^>]*>([\s\S]*?)</a>`)
	tag      = regexp.MustCompile(`<[^>]+>`)
	spaces   = regexp.MustCompile(`\s+`)
)

// Item は1つの記事。
type Item struct {
	Title     string
	URL       string
	Published time.Time
}

// Reader はページを取って記事を読む。
type Reader struct {
	client *http.Client
}

// NewReader は client でページを取る Reader を作る。
func NewReader(client *http.Client) *Reader {
	return &Reader{client: client}
}

// Read は、typ（rss か page）の pageURL から記事を新しい順に読む。page のときは pattern に当たるリンクだけを拾う。
// 記事が1件も取れなければ ErrNoItems を返す。
func (r *Reader) Read(ctx context.Context, pageURL, typ, pattern string) ([]Item, error) {
	body, finalURL, err := r.fetch(ctx, pageURL)
	if err != nil {
		return nil, err
	}

	var items []Item

	switch typ {
	case TypeRSS:
		items, err = ParseFeed(body)
	case TypePage:
		items, err = ParsePage(body, finalURL, pattern)
	default:
		return nil, fmt.Errorf("%w: %q", errUnknownType, typ)
	}

	if err != nil {
		return nil, err
	}

	if len(items) == 0 {
		return nil, ErrNoItems
	}

	return items, nil
}

// Preview は、登録の前に pageURL を見て、種類（rss か page）と記事を返す。
// 一覧のページで pattern がなければ、記事は空で ErrNoPattern を返す。
func (r *Reader) Preview(ctx context.Context, pageURL, pattern string) (string, []Item, error) {
	body, finalURL, err := r.fetch(ctx, pageURL)
	if err != nil {
		return "", nil, err
	}

	if IsFeed(body) {
		items, parseErr := ParseFeed(body)

		return TypeRSS, items, parseErr
	}

	if pattern == "" {
		return TypePage, nil, ErrNoPattern
	}

	items, err := ParsePage(body, finalURL, pattern)

	return TypePage, items, err
}

// IsFeed は body が RSS か Atom かを返す。
func IsFeed(body string) bool {
	return feedHead.MatchString(body)
}

// ParseFeed は RSS・Atom・RDF の記事を返す。すべての記事に日付があれば、新しい順に並べ直す。
func ParseFeed(body string) ([]Item, error) {
	var doc feedDoc

	dec := xml.NewDecoder(strings.NewReader(body))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity

	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode feed: %w", err)
	}

	var items []Item

	for _, it := range slices.Concat(doc.Channel.Items, doc.Items) {
		items = append(items, Item{
			Title:     clean(it.Title),
			URL:       strings.TrimSpace(it.Link),
			Published: parseDate(it.PubDate, it.Date),
		})
	}

	for _, e := range doc.Entries {
		items = append(items, Item{
			Title:     clean(e.Title),
			URL:       e.link(),
			Published: parseDate(e.Published, e.Updated),
		})
	}

	items = slices.DeleteFunc(items, func(it Item) bool { return it.URL == "" })

	if !slices.ContainsFunc(items, func(it Item) bool { return it.Published.IsZero() }) {
		slices.SortStableFunc(items, func(a, b Item) int { return b.Published.Compare(a.Published) })
	}

	return items, nil
}

// ParsePage は、一覧のページの中で pattern に当たるリンクを、ページに出てくる順（上が新しい前提）に返す。
// pattern は Go の正規表現（RE2）。
func ParsePage(body, base, pattern string) ([]Item, error) {
	if pattern == "" {
		return nil, ErrNoPattern
	}

	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("compile link_pattern: %w", err)
	}

	baseURL, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("parse base url: %w", err)
	}

	var items []Item

	for _, m := range anchor.FindAllStringSubmatch(body, -1) {
		ref, err := url.Parse(html.UnescapeString(strings.TrimSpace(m[1])))
		if err != nil {
			continue
		}

		link := baseURL.ResolveReference(ref).String()
		if !re.MatchString(link) || slices.ContainsFunc(items, func(it Item) bool { return it.URL == link }) {
			continue
		}

		title := clean(m[2])
		if title == "" {
			title = link
		}

		items = append(items, Item{Title: runes.Truncate(title, maxTitle), URL: link})
	}

	return items, nil
}

// fetch は pageURL を取り、本文と、転送のあとの URL を返す。
func (r *Reader) fetch(ctx context.Context, pageURL string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, http.NoBody)
	if err != nil {
		return "", "", fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("User-Agent", userAgent)

	res, err := r.client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("get %s: %w", pageURL, err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("%w: HTTP %d", errStatus, res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return "", "", fmt.Errorf("read %s: %w", pageURL, err)
	}

	return string(body), res.Request.URL.String(), nil
}

type feedDoc struct {
	Channel feedChannel `xml:"channel"`
	Items   []rssItem   `xml:"item"`
	Entries []atomEntry `xml:"entry"`
}

type feedChannel struct {
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	PubDate string `xml:"pubDate"`
	Date    string `xml:"date"`
}

type atomEntry struct {
	Title     string     `xml:"title"`
	Links     []atomLink `xml:"link"`
	Published string     `xml:"published"`
	Updated   string     `xml:"updated"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

// link は記事のリンクを返す。rel が alternate（か、ない）のものを優先する。
func (e atomEntry) link() string {
	for _, l := range e.Links {
		if l.Rel == "" || l.Rel == "alternate" {
			return strings.TrimSpace(l.Href)
		}
	}

	if len(e.Links) > 0 {
		return strings.TrimSpace(e.Links[0].Href)
	}

	return ""
}

// parseDate は、候補の中で最初に読める日付を返す。読めなければゼロの時刻を返す。
func parseDate(candidates ...string) time.Time {
	layouts := []string{time.RFC3339, time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", time.DateOnly}

	for _, c := range candidates {
		c = strings.TrimSpace(c)

		for _, l := range layouts {
			if t, err := time.Parse(l, c); err == nil {
				return t
			}
		}
	}

	return time.Time{}
}

// clean は、HTML のタグと文字参照を除き、空白をまとめる。
func clean(s string) string {
	s = tag.ReplaceAllString(html.UnescapeString(s), " ")

	return strings.TrimSpace(spaces.ReplaceAllString(html.UnescapeString(s), " "))
}
