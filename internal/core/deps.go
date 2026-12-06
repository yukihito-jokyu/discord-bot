// Package core は、feature から使う共通の部品をまとめて渡す。
package core

import (
	"log/slog"

	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/core/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/core/guard"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
)

// Deps は feature に渡す共通の部品。
type Deps struct {
	Agent   *agent.Agent
	Discord *discord.Client
	Guard   *guard.Guard
	Store   *store.Store
	Tools   *tool.Registry
	Logger  *slog.Logger
}
