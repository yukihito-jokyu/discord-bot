package discord

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/bwmarrin/discordgo"

	"github.com/yukihito-jokyu/discord-bot/internal/core/runes"
)

const (
	// forumTitleLen はフォーラムの投稿のタイトルの文字数の上限（Discord の上限）。
	forumTitleLen = 100
	// tagNameLen はフォーラムのタグの名前の文字数の上限（Discord の上限）。
	tagNameLen = 20
	// maxForumTags はフォーラムに作れるタグの数の上限（Discord の上限）。
	maxForumTags = 20
)

// ErrRejected は、Discord が頼みを断ったので、投稿が作られていないことを表す。
// 時間切れや通信のエラー、Discord 側の 5xx では、投稿が作られたかどうか分からないので、これを付けない。
var ErrRejected = errors.New("rejected by discord")

// CreateForumPost は forumID のフォーラムに title の投稿を作り、作ったスレッドの ID を返す。
// tagName のタグを付ける。タグがなければ作り、作れなければタグなしで投稿する。
func (c *Client) CreateForumPost(ctx context.Context, forumID, title, content, tagName string) (string, error) {
	var tags []string

	if tagID := c.forumTag(ctx, forumID, tagName); tagID != "" {
		tags = []string{tagID}
	}

	thread, err := c.session.ForumThreadStartComplex(forumID,
		&discordgo.ThreadStart{Name: runes.Truncate(title, forumTitleLen), AppliedTags: tags},
		&discordgo.MessageSend{Content: runes.Truncate(content, messageMaxLen)},
		discordgo.WithContext(ctx),
	)
	if err != nil {
		if rejected(err) {
			return "", fmt.Errorf("start forum thread: %w: %w", ErrRejected, err)
		}

		return "", fmt.Errorf("start forum thread: %w", err)
	}

	return thread.ID, nil
}

// ThreadStarter は、フォーラムのスレッドの題名と、最初の投稿の本文を返す。
// フォーラムのスレッドでは、最初の投稿の ID はスレッドの ID と同じ。
func (c *Client) ThreadStarter(ctx context.Context, threadID string) (string, string, error) {
	ch, err := c.session.Channel(threadID, discordgo.WithContext(ctx))
	if err != nil {
		return "", "", fmt.Errorf("get thread: %w", err)
	}

	m, err := c.session.ChannelMessage(threadID, threadID, discordgo.WithContext(ctx))
	if err != nil {
		return "", "", fmt.Errorf("get starter message: %w", err)
	}

	return ch.Name, m.Content, nil
}

// forumTag は forumID のフォーラムの name のタグの ID を返す。なければ作る。作れなければ空を返す。
func (c *Client) forumTag(ctx context.Context, forumID, name string) string {
	name = runes.Truncate(name, tagNameLen)

	forum, err := c.session.Channel(forumID, discordgo.WithContext(ctx))
	if err != nil {
		c.logger.WarnContext(ctx, "get forum", "error", err)

		return ""
	}

	if id := findTag(forum.AvailableTags, name); id != "" {
		return id
	}

	if len(forum.AvailableTags) >= maxForumTags {
		c.logger.WarnContext(ctx, "forum has too many tags", "tag", name)

		return ""
	}

	tags := slices.Concat(forum.AvailableTags, []discordgo.ForumTag{{Name: name}})

	edited, err := c.session.ChannelEdit(
		forumID,
		&discordgo.ChannelEdit{AvailableTags: &tags},
		discordgo.WithContext(ctx),
	)
	if err != nil {
		c.logger.WarnContext(ctx, "create forum tag", "tag", name, "error", err)

		return ""
	}

	return findTag(edited.AvailableTags, name)
}

// findTag は tags の中から name のタグの ID を探す。
func findTag(tags []discordgo.ForumTag, name string) string {
	for _, t := range tags {
		if t.Name == name {
			return t.ID
		}
	}

	return ""
}

// rejected は、err が Discord の 4xx の返事（頼みを断った）なら true を返す。
func rejected(err error) bool {
	var rest *discordgo.RESTError
	if !errors.As(err, &rest) || rest.Response == nil {
		return false
	}

	code := rest.Response.StatusCode

	return code >= http.StatusBadRequest && code < http.StatusInternalServerError
}
