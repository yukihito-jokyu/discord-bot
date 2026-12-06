// Command mihari は、Discord で持ち主の頼みに答え、巡回が見つけた新しい記事をフォーラムに載せる常駐の bot。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/agent"
	corediscord "github.com/yukihito-jokyu/discord-bot/internal/core/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/core/feed"
	"github.com/yukihito-jokyu/discord-bot/internal/core/guard"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/core/secret"
	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/fetch"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/quota"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/search"
	"github.com/yukihito-jokyu/discord-bot/internal/core/tool/target"
	"github.com/yukihito-jokyu/discord-bot/internal/feature/ask"
	"github.com/yukihito-jokyu/discord-bot/internal/feature/askarticle"
	"github.com/yukihito-jokyu/discord-bot/internal/feature/digest"
	"github.com/yukihito-jokyu/discord-bot/internal/feature/register"
	"github.com/yukihito-jokyu/discord-bot/internal/gateway/article"
	"github.com/yukihito-jokyu/discord-bot/internal/gateway/discord"
	"github.com/yukihito-jokyu/discord-bot/internal/pipeline"
	"github.com/yukihito-jokyu/discord-bot/internal/router"
)

const (
	// httpTimeout は、検索・本文取得・ページ取得の待ち時間の上限。
	httpTimeout = 30 * time.Second

	// 外部サービスごとの月の使用回数の上限（無料枠に収める）。
	exaMonthlyLimit       = 1000
	braveMonthlyLimit     = 1000
	tavilyMonthlyLimit    = 1000
	firecrawlMonthlyLimit = 500
)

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
	// optional は、なければそのサービスを使わない。
	required := []string{
		"DATABASE_URL", "DISCORD_BOT_TOKEN", "OWNER_ROLE_ID", "REQUEST_CHANNEL_ID", "FORUM_CHANNEL_ID",
		"ZAI_API_KEY", "ZAI_MODEL", "ZAI_ROUTER_MODEL",
	}
	optional := []string{"EXA_API_KEY", "BRAVE_API_KEY", "TAVILY_API_KEY", "FIRECRAWL_API_KEY"}

	env, err := secret.Load(os.Getenv, required, optional)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}

	st, err := store.New(ctx, env["DATABASE_URL"])
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()

	session, err := discord.NewSession(env["DISCORD_BOT_TOKEN"])
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}

	httpClient := &http.Client{Timeout: httpTimeout}

	// 振り分けとインジェクションの判定は、短い呼び出しなので別のモデルを使う。
	smallAgent := agent.New(env["ZAI_API_KEY"], env["ZAI_ROUTER_MODEL"])

	deps := core.Deps{
		Agent:   agent.New(env["ZAI_API_KEY"], env["ZAI_MODEL"]),
		Discord: corediscord.New(session, logger),
		Guard:   guard.New(smallAgent, logger),
		Store:   st,
		Tools:   tool.NewRegistry(tools(env, st, httpClient, logger)...),
		Logger:  logger,
	}

	// feature の登録表。タスクを足すときはここに1行足す。
	askFeature := ask.New()
	registerFeature := register.New()
	askArticleFeature := askarticle.New()
	digestFeature := digest.New(env["FORUM_CHANNEL_ID"], env["REQUEST_CHANNEL_ID"])

	r := router.New(router.Config{
		// LLM で選ぶのは、どこから来たかで決まらない頼みだけ。
		Features:   []router.Choice{askFeature, registerFeature},
		Fallback:   askFeature,
		Classifier: router.NewLLMClassifier(smallAgent),
		Rules: []router.Rule{
			{Source: request.SourceArticle, Feature: digestFeature},
			{Source: request.SourceMessage, ChannelID: env["REQUEST_CHANNEL_ID"], Feature: registerFeature},
			{Source: request.SourceMessage, ParentID: env["REQUEST_CHANNEL_ID"], Feature: registerFeature},
			{Source: request.SourceMessage, ParentID: env["FORUM_CHANNEL_ID"], Feature: askArticleFeature},
		},
		Logger: logger,
	})

	p := pipeline.New(r, deps,
		pipeline.OwnerOnly(env["OWNER_ROLE_ID"]),
		pipeline.GuardInput(deps.Guard, logger),
	)

	return runAll(ctx,
		discord.New(session, p, deps.Discord, logger).Run,
		article.New(st, p, logger).Run,
	)
}

// tools は使えるツールを作る。API キーのないサービスは使わない。
func tools(env map[string]string, st *store.Store, client *http.Client, logger *slog.Logger) []tool.Tool {
	q := quota.New(st, map[string]int{
		"exa":           exaMonthlyLimit,
		"brave":         braveMonthlyLimit,
		"tavily":        tavilyMonthlyLimit,
		fetch.QuotaName: firecrawlMonthlyLimit,
	})

	var providers []search.Provider

	if key := env["EXA_API_KEY"]; key != "" {
		providers = append(providers, search.NewExa(key, search.ExaEndpoint, client))
	}

	if key := env["BRAVE_API_KEY"]; key != "" {
		providers = append(providers, search.NewBrave(key, search.BraveEndpoint, client))
	}

	if key := env["TAVILY_API_KEY"]; key != "" {
		providers = append(providers, search.NewTavily(key, search.TavilyEndpoint, client))
	}

	all := target.Tools(st, feed.NewReader(client))

	if len(providers) > 0 {
		all = append(all, search.New(q, logger, providers...))
	} else {
		logger.Warn("no search provider configured")
	}

	if key := env["FIRECRAWL_API_KEY"]; key != "" {
		all = append(all, fetch.New(key, fetch.FirecrawlEndpoint, client, q))
	} else {
		logger.Warn("no fetch provider configured")
	}

	return all
}

// runAll は runs を同時に動かす。どれかが止まったら、ほかも止めて、すべてのエラーをまとめて返す。
func runAll(ctx context.Context, runs ...func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errs := make(chan error, len(runs))

	for _, fn := range runs {
		go func() {
			errs <- fn(ctx)

			cancel()
		}()
	}

	all := make([]error, 0, len(runs))
	for range runs {
		all = append(all, <-errs)
	}

	return errors.Join(all...)
}
