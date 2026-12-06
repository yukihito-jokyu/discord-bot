// Package target は、追う対象を扱うツール（preview_feed・add_target・list_targets）。
package target

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core/feed"
	"github.com/yukihito-jokyu/discord-bot/internal/core/jst"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
	"github.com/yukihito-jokyu/discord-bot/internal/core/weburl"
)

const (
	// previewItems は、確かめるときに見せる記事の数。
	previewItems = 5
	// maxNameLen は対象の名前（フォーラムのタグ）の文字数の上限。
	maxNameLen = 20

	typeKey    = "type"
	urlKey     = "url"
	patternKey = "link_pattern"
)

var (
	// errInvalid は、登録しようとした対象が決まりに合わないことを表す。
	errInvalid = errors.New("invalid target")

	idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// Store は追う対象の置き場（core/store）。
type Store interface {
	ListTargets(ctx context.Context) ([]store.Target, error)
	AddTarget(ctx context.Context, t store.Target) error
}

// Reader は対象のページを読む（core/feed）。Read は、記事が1件も取れなければエラーを返す。
type Reader interface {
	Read(ctx context.Context, pageURL, typ, pattern string) ([]feed.Item, error)
	Preview(ctx context.Context, pageURL, pattern string) (string, []feed.Item, error)
}

// Tools は、追う対象を扱う3つのツールを返す。
func Tools(s Store, r Reader) []tool.Tool {
	return []tool.Tool{&Preview{reader: r}, &Add{store: s, reader: r, now: time.Now}, &List{store: s}}
}

// Preview は preview_feed ツール。登録の前に、URL から記事が取れるかを確かめる。
type Preview struct {
	reader Reader
}

// Name はツールの名前を返す。
func (*Preview) Name() string {
	return "preview_feed"
}

// Description は LLM に読ませる説明を返す。
func (*Preview) Description() string {
	return "追う対象の候補の URL を取りに行き、種類（rss か page）と、取れる記事を新しい順に5件返す。" +
		"記事の一覧のページなら、記事のリンクだけに当たる link_pattern（Go の正規表現）を付けて確かめる。"
}

// Schema は入力の形を返す。
func (*Preview) Schema() tool.Schema {
	return tool.Schema{
		Properties: map[string]any{
			urlKey:     stringProp("候補の URL"),
			patternKey: stringProp("一覧のページのときだけ。記事のリンクに当たる正規表現"),
		},
		Required: []string{urlKey},
	}
}

// Run は候補の URL を確かめた結果を返す。
func (p *Preview) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		URL         string `json:"url"`
		LinkPattern string `json:"link_pattern"` //nolint:tagliatelle // ツールの入力は store の項目の名前に合わせる
	}

	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("decode input: %w", err)
	}

	typ, items, err := p.reader.Preview(ctx, in.URL, in.LinkPattern)
	if errors.Is(err, feed.ErrNoPattern) {
		return "種類: page\n記事の一覧のページ。記事のリンクを見分ける link_pattern を付けて、もう一度確かめる。", nil
	}

	if err != nil {
		return "", fmt.Errorf("preview %s: %w", in.URL, err)
	}

	var b strings.Builder

	fmt.Fprintf(&b, "種類: %s\n見つかった記事: %d 件\n", typ, len(items))

	for _, it := range items[:min(previewItems, len(items))] {
		fmt.Fprintf(&b, "- %s\n  %s", it.Title, it.URL)

		if !it.Published.IsZero() {
			fmt.Fprintf(&b, "（%s）", it.Published.Format(time.DateOnly))
		}

		b.WriteString("\n")
	}

	return b.String(), nil
}

// Add は add_target ツール。持ち主の OK が出た対象を登録する。
type Add struct {
	store  Store
	reader Reader
	now    func() time.Time
}

// Name はツールの名前を返す。
func (*Add) Name() string {
	return "add_target"
}

// Description は LLM に読ませる説明を返す。
func (*Add) Description() string {
	return "追う対象を1件登録する。持ち主が「これで追う」と OK を出したときだけ使う。" +
		"登録の前に、記事が取れるかをもう一度確かめる。"
}

// Schema は入力の形を返す。
func (*Add) Schema() tool.Schema {
	return tool.Schema{
		Properties: map[string]any{
			"id":       stringProp("小文字の英数字とハイフン。ほかの対象と重ねない"),
			"name":     stringProp("フォーラムのタグになる名前。20文字以内"),
			urlKey:     stringProp("RSS か Atom の URL、または記事の一覧のページの URL"),
			typeKey:    map[string]any{"type": "string", "enum": []string{feed.TypeRSS, feed.TypePage}},
			patternKey: stringProp("page のときだけ。記事のリンクに当たる正規表現"),
		},
		Required: []string{"id", "name", urlKey, typeKey},
	}
}

// Run は対象を確かめてから登録する。
func (a *Add) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		URL         string `json:"url"`
		Type        string `json:"type"`
		LinkPattern string `json:"link_pattern"` //nolint:tagliatelle // ツールの入力は store の項目の名前に合わせる
	}

	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("decode input: %w", err)
	}

	t := store.Target{ID: in.ID, Name: in.Name, URL: in.URL, Type: in.Type, LinkPattern: in.LinkPattern}

	if err := validate(t); err != nil {
		return "", err
	}

	items, err := a.reader.Read(ctx, t.URL, t.Type, t.LinkPattern)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", t.URL, err)
	}

	t.Added = jst.In(a.now()).Format(time.DateOnly)

	if err := a.store.AddTarget(ctx, t); errors.Is(err, store.ErrTargetExists) {
		return "同じ ID か URL の対象が、もう登録されている。足さなかった。", nil
	} else if err != nil {
		return "", fmt.Errorf("add target: %w", err)
	}

	return fmt.Sprintf("登録した。次の巡回（毎朝7時）で、最新の1件（%s）を載せる。", items[0].Title), nil
}

// List は list_targets ツール。追っている対象を返す。
type List struct {
	store Store
}

// Name はツールの名前を返す。
func (*List) Name() string {
	return "list_targets"
}

// Description は LLM に読ませる説明を返す。
func (*List) Description() string {
	return "追っている対象の名前と URL を返す。"
}

// Schema は入力の形を返す。入力はない。
func (*List) Schema() tool.Schema {
	return tool.Schema{Properties: map[string]any{}}
}

// Run は追っている対象を返す。
func (l *List) Run(ctx context.Context, _ json.RawMessage) (string, error) {
	targets, err := l.store.ListTargets(ctx)
	if err != nil {
		return "", fmt.Errorf("list targets: %w", err)
	}

	if len(targets) == 0 {
		return "追っている対象はない。", nil
	}

	var b strings.Builder
	for _, t := range targets {
		fmt.Fprintf(&b, "%s\n%s\n\n", t.Name, t.URL)
	}

	return strings.TrimSpace(b.String()), nil
}

// stringProp は、説明の付いた文字列の入力の形を返す。
func stringProp(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// validate は対象が決まりに合うかを確かめる。
func validate(t store.Target) error {
	switch {
	case !idPattern.MatchString(t.ID):
		return fmt.Errorf("%w: id must be lowercase letters, digits and hyphens: %q", errInvalid, t.ID)
	case t.Name == "" || len([]rune(t.Name)) > maxNameLen:
		return fmt.Errorf("%w: name must be 1-%d characters: %q", errInvalid, maxNameLen, t.Name)
	case !weburl.Valid(t.URL):
		return fmt.Errorf("%w: url must be http or https: %q", errInvalid, t.URL)
	case t.Type == feed.TypeRSS:
		return nil
	case t.Type != feed.TypePage:
		return fmt.Errorf("%w: type must be rss or page: %q", errInvalid, t.Type)
	case t.LinkPattern == "":
		return fmt.Errorf("%w: link_pattern is required for a page", errInvalid)
	}

	if _, err := regexp.Compile(t.LinkPattern); err != nil {
		return fmt.Errorf("%w: link_pattern: %w", errInvalid, err)
	}

	return nil
}
