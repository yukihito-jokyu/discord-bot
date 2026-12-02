// Package discord は、Discord で mihari へのメンションを受け、agent の返事をスレッドに返す。
package discord

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
)

const (
	// strangerReply は持ち主以外に返す言葉。
	strangerReply = "…誰。"
	// failedReply は返事を作れなかったときに返す言葉。
	failedReply = "…うまく答えられなかった。"
	// threadNameLen はスレッド名に使う質問の先頭の文字数。
	threadNameLen = 50
	// threadArchiveMinutes は、発言がないスレッドを自動でアーカイブするまでの分数。
	threadArchiveMinutes = 1440
	// historyLimit はスレッドから読む発言の数（API 1回で取れる上限）。
	historyLimit = 50
	// messageMaxLen は Discord の1メッセージの文字数の上限。
	messageMaxLen = 2000
)

// Replier は会話の履歴から次の返事を作る。
type Replier interface {
	Reply(ctx context.Context, history []agent.Message) (string, error)
}

// Bot は Discord との接続を持ち、メンションに答える。
type Bot struct {
	session     *discordgo.Session
	ownerRoleID string
	replier     Replier
	logger      *slog.Logger
}

// New は、token で Discord に接続し、ownerRoleID のロールを持つ人にだけ答える Bot を作る。
func New(token, ownerRoleID string, replier Replier, logger *slog.Logger) (*Bot, error) {
	session, err := discordgo.New("Bot " + token)
	if err != nil {
		return nil, fmt.Errorf("create discord session: %w", err)
	}

	session.Identify.Intents = discordgo.IntentsGuildMessages | discordgo.IntentMessageContent

	return &Bot{
		session:     session,
		ownerRoleID: ownerRoleID,
		replier:     replier,
		logger:      logger,
	}, nil
}

// Run は Discord に接続し、ctx が終わるまでメンションに答え続ける。
func (b *Bot) Run(ctx context.Context) error {
	// discordgo のハンドラーは ctx を受け取らないので、ここで包んで渡す。
	b.session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate) {
		b.onMessageCreate(ctx, s, m)
	})

	if err := b.session.Open(); err != nil {
		return fmt.Errorf("open discord session: %w", err)
	}

	b.logger.InfoContext(ctx, "mihari started")
	<-ctx.Done()
	b.logger.InfoContext(ctx, "mihari stopping")

	if err := b.session.Close(); err != nil {
		return fmt.Errorf("close discord session: %w", err)
	}

	return nil
}

func (b *Bot) onMessageCreate(ctx context.Context, s *discordgo.Session, m *discordgo.MessageCreate) {
	botID := s.State.User.ID
	if m.Author == nil || m.Author.Bot || !mentions(m.Message, botID) {
		return
	}

	logger := b.logger.With("channel_id", m.ChannelID, "message_id", m.ID, "author_id", m.Author.ID)

	// DM にはロールがないので、持ち主として扱わない。
	if m.Member == nil || !slices.Contains(m.Member.Roles, b.ownerRoleID) {
		if _, err := s.ChannelMessageSendReply(m.ChannelID, strangerReply, m.Reference()); err != nil {
			logger.ErrorContext(ctx, "send stranger reply", "error", err)
		}

		return
	}

	// メンションだけで質問がないときは答えない。
	if stripMention(m.Content, botID) == "" {
		return
	}

	threadID, history, err := b.prepare(ctx, s, m, botID)
	if err != nil {
		logger.ErrorContext(ctx, "prepare thread", "error", err)

		return
	}

	logger = logger.With("thread_id", threadID)

	if typingErr := s.ChannelTyping(threadID); typingErr != nil {
		logger.WarnContext(ctx, "send typing", "error", typingErr)
	}

	reply, err := b.replier.Reply(ctx, history)
	if err != nil {
		logger.ErrorContext(ctx, "create reply", "error", err)

		reply = failedReply
	}

	for _, chunk := range split(reply, messageMaxLen) {
		if _, sendErr := s.ChannelMessageSend(threadID, chunk); sendErr != nil {
			logger.ErrorContext(ctx, "send reply", "error", sendErr)

			return
		}
	}
}

// prepare は返事を書くスレッドと、agent に渡す履歴を用意する。
// スレッドの中のメッセージならそのスレッドの履歴を読み、
// 普通のチャンネルのメッセージならそこからスレッドを作る。
func (b *Bot) prepare(
	ctx context.Context,
	s *discordgo.Session,
	m *discordgo.MessageCreate,
	botID string,
) (string, []agent.Message, error) {
	channel, err := s.Channel(m.ChannelID)
	if err != nil {
		return "", nil, fmt.Errorf("get channel: %w", err)
	}

	if channel.IsThread() {
		history, historyErr := b.threadHistory(ctx, s, channel, botID)
		if historyErr != nil {
			return "", nil, historyErr
		}

		return channel.ID, history, nil
	}

	question := stripMention(m.Content, botID)

	thread, err := s.MessageThreadStart(m.ChannelID, m.ID, threadName(question), threadArchiveMinutes)
	if err != nil {
		return "", nil, fmt.Errorf("start thread: %w", err)
	}

	// メッセージに付いてくるメンバー情報には User がないので、ニックネームだけを見る。
	name := m.Member.Nick
	if name == "" {
		name = m.Author.DisplayName()
	}

	return thread.ID, []agent.Message{{Role: agent.RoleUser, Text: withName(name, question)}}, nil
}

// threadHistory はスレッドの直近の発言を古い順に読む。
// mihari の発言は assistant、bot 以外の人の発言は表示名を付けて user として返す。
func (b *Bot) threadHistory(
	ctx context.Context,
	s *discordgo.Session,
	thread *discordgo.Channel,
	botID string,
) ([]agent.Message, error) {
	messages, err := s.ChannelMessages(thread.ID, historyLimit, "", "", "")
	if err != nil {
		return nil, fmt.Errorf("get thread messages: %w", err)
	}

	// API は新しい順に返すので、古い順に並べ替える。
	slices.Reverse(messages)

	names := map[string]string{}
	history := make([]agent.Message, 0, len(messages))

	for _, m := range messages {
		m, err = resolveStarter(s, m)
		if err != nil {
			return nil, err
		}

		text, ok := conversationText(m, botID)
		if !ok {
			continue
		}

		switch {
		case m.Author.ID == botID:
			history = append(history, agent.Message{Role: agent.RoleAssistant, Text: text})
		case !m.Author.Bot:
			name := b.displayName(ctx, s, thread.GuildID, m.Author, names)
			history = append(history, agent.Message{Role: agent.RoleUser, Text: withName(name, text)})
		}
	}

	return history, nil
}

// displayName はサーバーでの表示名を返す。
// 取ったものは cache に入れ、同じ人について何度も API を呼ばないようにする。
// メンバー情報が取れないときは、アカウントの表示名を使う。
func (b *Bot) displayName(
	ctx context.Context,
	s *discordgo.Session,
	guildID string,
	user *discordgo.User,
	cache map[string]string,
) string {
	if name, ok := cache[user.ID]; ok {
		return name
	}

	name := user.DisplayName()

	member, err := s.GuildMember(guildID, user.ID)
	if err != nil {
		b.logger.WarnContext(ctx, "get guild member", "guild_id", guildID, "user_id", user.ID, "error", err)
	} else {
		member.User = user
		name = member.DisplayName()
	}

	cache[user.ID] = name

	return name
}

// resolveStarter は、スレッドの最初に置かれる「元のメッセージを指す発言」を、元のメッセージに置き換える。
// メッセージから作ったスレッドでは、元のメッセージは親チャンネルにある。
func resolveStarter(s *discordgo.Session, m *discordgo.Message) (*discordgo.Message, error) {
	if m.Type != discordgo.MessageTypeThreadStarterMessage || m.MessageReference == nil {
		return m, nil
	}

	starter, err := s.ChannelMessage(m.MessageReference.ChannelID, m.MessageReference.MessageID)
	if err != nil {
		return nil, fmt.Errorf("get thread starter message: %w", err)
	}

	return starter, nil
}

// conversationText は、会話として扱う発言なら、メンションを除いた本文を返す。
func conversationText(m *discordgo.Message, botID string) (string, bool) {
	if m.Type != discordgo.MessageTypeDefault && m.Type != discordgo.MessageTypeReply {
		return "", false
	}

	if m.Author == nil {
		return "", false
	}

	text := stripMention(m.Content, botID)

	return text, text != ""
}

// mentions は、m が userID の人にメンションしているかを返す。
func mentions(m *discordgo.Message, userID string) bool {
	return slices.ContainsFunc(m.Mentions, func(u *discordgo.User) bool {
		return u.ID == userID
	})
}

// stripMention は本文から userID へのメンションを取り除く。
func stripMention(content, userID string) string {
	content = strings.ReplaceAll(content, "<@"+userID+">", "")
	content = strings.ReplaceAll(content, "<@!"+userID+">", "")

	return strings.TrimSpace(content)
}

// withName は発言の頭に話し手の名前を付ける。
func withName(name, text string) string {
	return name + ": " + text
}

// threadName は質問の先頭からスレッド名を作る。
func threadName(question string) string {
	name := strings.Join(strings.Fields(question), " ")
	if r := []rune(name); len(r) > threadNameLen {
		name = string(r[:threadNameLen])
	}

	return name
}

// split は text を maxLen 文字以下のかたまりに分ける。
func split(text string, maxLen int) []string {
	runes := []rune(text)
	chunks := make([]string, 0, len(runes)/maxLen+1)

	for len(runes) > maxLen {
		chunks = append(chunks, string(runes[:maxLen]))
		runes = runes[maxLen:]
	}

	return append(chunks, string(runes))
}
