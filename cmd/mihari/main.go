// Command mihari は、Discord で持ち主の質問に答える常駐の bot。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	"github.com/yukihito-jokyu/discord-bot/internal/gateway/discord"
)

// errMissingEnv は、必要な環境変数が空であることを表す。
var errMissingEnv = errors.New("missing environment variables")

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// GKE は Pod を止めるときに SIGTERM を送る。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	err := run(ctx, logger)

	stop()

	if err != nil {
		logger.ErrorContext(ctx, "mihari stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	env, err := loadEnv("DISCORD_BOT_TOKEN", "ZAI_API_KEY", "ZAI_MODEL", "OWNER_ROLE_ID")
	if err != nil {
		return err
	}

	a := agent.New(env["ZAI_API_KEY"], env["ZAI_MODEL"])

	bot, err := discord.New(env["DISCORD_BOT_TOKEN"], env["OWNER_ROLE_ID"], a, logger)
	if err != nil {
		return fmt.Errorf("create bot: %w", err)
	}

	if err := bot.Run(ctx); err != nil {
		return fmt.Errorf("run bot: %w", err)
	}

	return nil
}

// loadEnv は names の環境変数を読む。1つでも空なら、空のものをまとめてエラーにする。
func loadEnv(names ...string) (map[string]string, error) {
	env := make(map[string]string, len(names))

	var missing []string

	for _, name := range names {
		v := os.Getenv(name)
		if v == "" {
			missing = append(missing, name)

			continue
		}

		env[name] = v
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: %v", errMissingEnv, missing)
	}

	return env, nil
}
