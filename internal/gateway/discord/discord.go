// Package discord は、Discord での mihari へのメンションを Request にして共通の層に通し、返事を投稿する。
package discord

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/bwmarrin/discordgo"

	corediscord "github.com/yukihito-jokyu/discord-bot/internal/core/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
)

// Handler は Request を処理して Response を返す（pipeline）。
type Handler interface {
	Handle(ctx context.Context, req request.Request) (request.Response, error)
}

// Gateway は Discord との接続を持ち、メンションを Handler に渡す。
type Gateway struct {
	session *discordgo.Session
	handler Handler
	poster  *corediscord.Client
	logger  *slog.Logger
}

// NewSession は、token で Discord に接続するためのセッションを作る。
// mihari が受け取る出来事（Intents）もここで決める。
func NewSession(token string) (*discordgo.Session, error) {
	session, err := discordgo.New("Bot " + token)
	if err != nil {
		return nil, fmt.Errorf("create discord session: %w", err)
	}

	session.Identify.Intents = discordgo.IntentsGuildMessages | discordgo.IntentMessageContent

	return session, nil
}

// New は、session で受けたメンションを handler に渡し、返事を poster で投稿する Gateway を作る。
func New(session *discordgo.Session, handler Handler, poster *corediscord.Client, logger *slog.Logger) *Gateway {
	return &Gateway{session: session, handler: handler, poster: poster, logger: logger}
}

// Run は Discord に接続し、ctx が終わるまでメンションを受け続ける。
func (g *Gateway) Run(ctx context.Context) error {
	// discordgo のハンドラーは ctx を受け取らないので、ここで包んで渡す。
	g.session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate) {
		g.onMessageCreate(ctx, s, m)
	})

	if err := g.session.Open(); err != nil {
		return fmt.Errorf("open discord session: %w", err)
	}

	g.logger.InfoContext(ctx, "mihari started")
	<-ctx.Done()
	g.logger.InfoContext(ctx, "mihari stopping")

	if err := g.session.Close(); err != nil {
		return fmt.Errorf("close discord session: %w", err)
	}

	return nil
}

func (g *Gateway) onMessageCreate(ctx context.Context, s *discordgo.Session, m *discordgo.MessageCreate) {
	botID := s.State.User.ID
	if m.Author == nil || m.Author.Bot || !mentions(m.Message, botID) {
		return
	}

	// メンションだけで質問がないときは答えない。
	text := corediscord.StripMention(m.Content, botID)
	if text == "" {
		return
	}

	logger := g.logger.With("channel_id", m.ChannelID, "message_id", m.ID, "author_id", m.Author.ID)

	req, err := toRequest(ctx, s, m, text)
	if err != nil {
		logger.ErrorContext(ctx, "build request", "error", err)

		return
	}

	res, err := g.handler.Handle(ctx, req)
	if err != nil {
		logger.ErrorContext(ctx, "handle request", "error", err)

		return
	}

	if res.Text == "" {
		return
	}

	if err := g.poster.Send(ctx, res.ChannelID, res.Text); err != nil {
		logger.ErrorContext(ctx, "send response", "response_channel_id", res.ChannelID, "error", err)
	}
}

// toRequest はメッセージを Request にする。
func toRequest(
	ctx context.Context,
	s *discordgo.Session,
	m *discordgo.MessageCreate,
	text string,
) (request.Request, error) {
	channel, err := s.Channel(m.ChannelID, discordgo.WithContext(ctx))
	if err != nil {
		return request.Request{}, fmt.Errorf("get channel: %w", err)
	}

	req := request.Request{
		Source:    request.SourceMessage,
		GuildID:   m.GuildID,
		ChannelID: m.ChannelID,
		MessageID: m.ID,
		Author:    request.Author{ID: m.Author.ID, Name: m.Author.DisplayName()},
		Text:      text,
	}

	if channel.IsThread() {
		req.ParentID = channel.ParentID
	}

	// DM にはメンバー情報がないので、ロールは空になる。
	// メッセージに付いてくるメンバー情報には User がないので、ニックネームだけを見る。
	if m.Member != nil {
		req.Author.RoleIDs = m.Member.Roles

		if m.Member.Nick != "" {
			req.Author.Name = m.Member.Nick
		}
	}

	return req, nil
}

// mentions は、m が userID の人にメンションしているかを返す。
func mentions(m *discordgo.Message, userID string) bool {
	return slices.ContainsFunc(m.Mentions, func(u *discordgo.User) bool {
		return u.ID == userID
	})
}
