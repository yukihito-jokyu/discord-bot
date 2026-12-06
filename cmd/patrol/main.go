// Command patrol は巡回の CronJob。追う対象を巡回し、新しい記事を store に書く。
//
//	patrol                                     巡回する
//	patrol import -watch <watch.json> -seen <seen.json>   今の watch-bot の対象と見た記事を store に入れる
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	corediscord "github.com/yukihito-jokyu/discord-bot/internal/core/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/core/feed"
	"github.com/yukihito-jokyu/discord-bot/internal/core/secret"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/patrol"
)

// httpTimeout は、ページを取るときの待ち時間の上限。
const httpTimeout = 30 * time.Second

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	// GKE は Job を止めるときに SIGTERM を送る。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	var err error
	if len(os.Args) > 1 && os.Args[1] == "import" {
		err = runImport(ctx, logger, os.Args[2:])
	} else {
		err = runPatrol(ctx, logger)
	}

	stop()

	if err != nil {
		logger.ErrorContext(ctx, "patrol failed", "error", err)
		os.Exit(1)
	}
}

func runPatrol(ctx context.Context, logger *slog.Logger) error {
	env, err := secret.Load(os.Getenv, []string{"DATABASE_URL", "DISCORD_BOT_TOKEN", "REQUEST_CHANNEL_ID"}, nil)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}

	st, err := store.New(ctx, env["DATABASE_URL"])
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()

	// 知らせるだけなので、Gateway にはつながず REST だけを使う。
	session, err := discordgo.New("Bot " + env["DISCORD_BOT_TOKEN"])
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}

	reader := feed.NewReader(&http.Client{Timeout: httpTimeout})
	p := patrol.New(st, reader, corediscord.New(session, logger), env["REQUEST_CHANNEL_ID"], logger)

	if err := p.Run(ctx); err != nil {
		return fmt.Errorf("run patrol: %w", err)
	}

	return nil
}

func runImport(ctx context.Context, logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	watchPath := fs.String("watch", "", "今の watch-bot の config/watch.json")
	seenPath := fs.String("seen", "", "今の watch-bot の discord-data/watch/seen.json")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}

	watchJSON, err := os.ReadFile(*watchPath)
	if err != nil {
		return fmt.Errorf("read watch.json: %w", err)
	}

	seenJSON, err := os.ReadFile(*seenPath)
	if err != nil {
		return fmt.Errorf("read seen.json: %w", err)
	}

	env, err := secret.Load(os.Getenv, []string{"DATABASE_URL"}, nil)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}

	st, err := store.New(ctx, env["DATABASE_URL"])
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()

	added, err := patrol.Import(ctx, st, watchJSON, seenJSON)
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}

	logger.InfoContext(ctx, "imported", "added_targets", added)

	return nil
}
