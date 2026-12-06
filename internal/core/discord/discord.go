// Package discord は、feature から使う Discord の操作（投稿、スレッド、履歴）をまとめる。
package discord

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/yukihito-jokyu/discord-bot/internal/core/runes"
)

const (
	// messageMaxLen は Discord の1メッセージの文字数の上限。
	messageMaxLen = 2000
	// threadNameLen はスレッド名の文字数の上限（Discord の上限は 100）。
	threadNameLen = 50
	// threadArchiveMinutes は、発言がないスレッドを自動でアーカイブするまでの分数。
	threadArchiveMinutes = 1440
	// historyLimit はスレッドから読む発言の数（API 1回で取れる上限）。
	historyLimit = 50
)

// Post はスレッドの中の1つの発言。
type Post struct {
	AuthorName string // サーバーでの表示名。mihari の発言では空
	Text       string // mihari へのメンションを除いた本文
	FromBot    bool   // mihari 自身の発言なら true
}

// Client は Discord の REST の操作を行う。
type Client struct {
	session *discordgo.Session
	logger  *slog.Logger
}

// New は、session を使って Discord を操作する Client を作る。
func New(session *discordgo.Session, logger *slog.Logger) *Client {
	return &Client{session: session, logger: logger}
}

// Send は text を channelID に投稿する。2000 文字を超えるときは分けて送る。
func (c *Client) Send(ctx context.Context, channelID, text string) error {
	for _, chunk := range split(text, messageMaxLen) {
		if _, err := c.session.ChannelMessageSend(channelID, chunk, discordgo.WithContext(ctx)); err != nil {
			return fmt.Errorf("send message: %w", err)
		}
	}

	return nil
}

// Typing は channelID に「入力中」を出す。
func (c *Client) Typing(ctx context.Context, channelID string) error {
	if err := c.session.ChannelTyping(channelID, discordgo.WithContext(ctx)); err != nil {
		return fmt.Errorf("send typing: %w", err)
	}

	return nil
}

// StartThread は、channelID の messageID のメッセージからスレッドを作り、その ID を返す。
// スレッド名には title の先頭を使う。
func (c *Client) StartThread(ctx context.Context, channelID, messageID, title string) (string, error) {
	thread, err := c.session.MessageThreadStart(
		channelID,
		messageID,
		threadName(title),
		threadArchiveMinutes,
		discordgo.WithContext(ctx),
	)
	if err != nil {
		return "", fmt.Errorf("start thread: %w", err)
	}

	return thread.ID, nil
}

// ThreadHistory はスレッドの直近の発言を古い順に返す。
// mihari の発言と、speakerID の人の発言だけを返す。ほかの人の発言は、持ち主の確認も入力の確認も
// 通っていないので、LLM に渡さないよう捨てる。
func (c *Client) ThreadHistory(ctx context.Context, guildID, threadID, speakerID string) ([]Post, error) {
	messages, err := c.session.ChannelMessages(threadID, historyLimit, "", "", "", discordgo.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("get thread messages: %w", err)
	}

	// API は新しい順に返すので、古い順に並べ替える。
	slices.Reverse(messages)

	botID := c.session.State.User.ID
	names := map[string]string{}
	posts := make([]Post, 0, len(messages))

	for _, m := range messages {
		m, err = c.resolveStarter(ctx, m)
		if err != nil {
			return nil, err
		}

		text, ok := conversationText(m, botID, speakerID)
		if !ok {
			continue
		}

		if m.Author.ID == botID {
			posts = append(posts, Post{Text: text, FromBot: true})

			continue
		}

		posts = append(posts, Post{AuthorName: c.displayName(ctx, guildID, m.Author, names), Text: text})
	}

	return posts, nil
}

// resolveStarter は、スレッドの最初に置かれる「元のメッセージを指す発言」を、元のメッセージに置き換える。
// メッセージから作ったスレッドでは、元のメッセージは親チャンネルにある。
func (c *Client) resolveStarter(ctx context.Context, m *discordgo.Message) (*discordgo.Message, error) {
	if m.Type != discordgo.MessageTypeThreadStarterMessage || m.MessageReference == nil {
		return m, nil
	}

	starter, err := c.session.ChannelMessage(
		m.MessageReference.ChannelID,
		m.MessageReference.MessageID,
		discordgo.WithContext(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("get thread starter message: %w", err)
	}

	return starter, nil
}

// displayName はサーバーでの表示名を返す。
// 取ったものは cache に入れ、同じ人について何度も API を呼ばないようにする。
// メンバー情報が取れないときは、アカウントの表示名を使う。
func (c *Client) displayName(
	ctx context.Context,
	guildID string,
	user *discordgo.User,
	cache map[string]string,
) string {
	if name, ok := cache[user.ID]; ok {
		return name
	}

	name := user.DisplayName()

	member, err := c.session.GuildMember(guildID, user.ID, discordgo.WithContext(ctx))
	if err != nil {
		c.logger.WarnContext(ctx, "get guild member", "guild_id", guildID, "user_id", user.ID, "error", err)
	} else {
		member.User = user
		name = member.DisplayName()
	}

	cache[user.ID] = name

	return name
}

// StripMention は本文から userID へのメンションを取り除く。
func StripMention(content, userID string) string {
	content = strings.ReplaceAll(content, "<@"+userID+">", "")
	content = strings.ReplaceAll(content, "<@!"+userID+">", "")

	return strings.TrimSpace(content)
}

// conversationText は、会話として扱う発言なら、メンションを除いた本文を返す。
// 会話として扱うのは、mihari（botID）か speakerID の人の、普通の発言と返信だけ。
func conversationText(m *discordgo.Message, botID, speakerID string) (string, bool) {
	if m.Type != discordgo.MessageTypeDefault && m.Type != discordgo.MessageTypeReply {
		return "", false
	}

	if m.Author == nil || (m.Author.ID != botID && m.Author.ID != speakerID) {
		return "", false
	}

	text := StripMention(m.Content, botID)

	return text, text != ""
}

// threadName は title の先頭からスレッド名を作る。
func threadName(title string) string {
	return runes.Truncate(strings.Join(strings.Fields(title), " "), threadNameLen)
}

// split は text を maxLen 文字以下のかたまりに分ける。
func split(text string, maxLen int) []string {
	chars := []rune(text)
	chunks := make([]string, 0, len(chars)/maxLen+1)

	for len(chars) > maxLen {
		chunks = append(chunks, string(chars[:maxLen]))
		chars = chars[maxLen:]
	}

	return append(chunks, string(chars))
}
