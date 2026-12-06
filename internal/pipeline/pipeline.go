// Package pipeline は Request を共通の層（ミドルウェア）に順に通し、最後に feature に渡す。
package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/feature"
)

const (
	// strangerReply は持ち主以外に返す言葉。
	strangerReply = "…誰。"
	// blockedReply は、AI への指示が仕込まれた入力を止めたときに返す言葉。
	blockedReply = "…それはやらない。"
)

// Handler は Request を処理して Response を返す。
type Handler func(ctx context.Context, req request.Request) (request.Response, error)

// Middleware は Handler の前後に共通の処理を挟む。
type Middleware func(next Handler) Handler

// Router は Request を受け持つ feature を選ぶ。
type Router interface {
	Route(ctx context.Context, req request.Request) feature.Feature
}

// Pipeline は Request をミドルウェアに順に通し、router が選んだ feature に渡す。
type Pipeline struct {
	handler Handler
}

// New は、middlewares を前から順に通したあと、router が選んだ feature に deps を渡して処理させる Pipeline を作る。
func New(router Router, deps core.Deps, middlewares ...Middleware) *Pipeline {
	h := Handler(func(ctx context.Context, req request.Request) (request.Response, error) {
		f := router.Route(ctx, req)

		res, err := f.Handle(ctx, req, deps)
		if err != nil {
			return request.Response{}, fmt.Errorf("handle %s: %w", f.Name(), err)
		}

		return res, nil
	})

	// 前に書いたミドルウェアが先に動くように、後ろから包む。
	for _, m := range slices.Backward(middlewares) {
		h = m(h)
	}

	return &Pipeline{handler: h}
}

// Handle は req を共通の層に通して処理する。
func (p *Pipeline) Handle(ctx context.Context, req request.Request) (request.Response, error) {
	return p.handler(ctx, req)
}

// Detector は、文に AI への指示が仕込まれているかを確かめる（core/guard）。
type Detector interface {
	Detect(ctx context.Context, text string) (bool, string)
}

// GuardInput は、Discord のメッセージに AI への指示が仕込まれていれば、短く断って先に進めない。
// 止めた理由は警告のログに残す。
func GuardInput(detector Detector, logger *slog.Logger) Middleware {
	return func(next Handler) Handler {
		return func(ctx context.Context, req request.Request) (request.Response, error) {
			if req.Source != request.SourceMessage {
				return next(ctx, req)
			}

			if injected, reason := detector.Detect(ctx, req.Text); injected {
				logger.WarnContext(
					ctx,
					"block input",
					"channel_id",
					req.ChannelID,
					"message_id",
					req.MessageID,
					"author_id",
					req.Author.ID,
					"reason",
					reason,
				)

				return request.Response{ChannelID: req.ChannelID, Text: blockedReply}, nil
			}

			return next(ctx, req)
		}
	}
}

// OwnerOnly は、Discord のメッセージを送った人が ownerRoleID のロールを持っていなければ、
// 「…誰。」と返して先に進めない。巡回からの Request は確かめない。
func OwnerOnly(ownerRoleID string) Middleware {
	return func(next Handler) Handler {
		return func(ctx context.Context, req request.Request) (request.Response, error) {
			if req.Source == request.SourceMessage && !slices.Contains(req.Author.RoleIDs, ownerRoleID) {
				return request.Response{ChannelID: req.ChannelID, Text: strangerReply}, nil
			}

			return next(ctx, req)
		}
	}
}
