// Package router は Request を受け持つ feature を選ぶ。
// まずルール（どこから来たか）で決め、決まらないときだけ LLM に分類させる。
package router

import (
	"context"
	"log/slog"

	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/feature"
)

// Rule は「どこから来たか」で feature を決めるルール。
// 空の欄は条件にしない。Source は省くと SourceMessage として扱う。
type Rule struct {
	Source    request.Source
	ChannelID string
	ParentID  string
	Feature   feature.Feature
}

// Choice は、ルールで決まらない頼みのときに、LLM が選べる feature。
type Choice interface {
	feature.Feature
	// Description は、LLM で振り分けるときに読ませる説明。
	Description() string
}

// Candidate は LLM が選ぶ候補。
type Candidate struct {
	Name        string
	Description string
}

// Classifier は、ルールで決まらなかった Request を、候補の中から1つに分類し、その名前を返す。
type Classifier interface {
	Classify(ctx context.Context, req request.Request, candidates []Candidate) (string, error)
}

// Config は Router を作るのに要るもの。
type Config struct {
	// Features は、ルールで決まらない頼みのときに LLM が選べる feature。
	Features []Choice
	// Fallback は、LLM の分類が失敗したとき、または知らない名前が返ったときに使う feature。
	Fallback   feature.Feature
	Classifier Classifier
	Rules      []Rule
	Logger     *slog.Logger
}

// Router は Request を受け持つ feature を選ぶ。
type Router struct {
	features   []Choice
	fallback   feature.Feature
	classifier Classifier
	rules      []Rule
	logger     *slog.Logger
}

// New は cfg から Router を作る。
func New(cfg Config) *Router {
	return &Router{
		features:   cfg.Features,
		fallback:   cfg.Fallback,
		classifier: cfg.Classifier,
		rules:      cfg.Rules,
		logger:     cfg.Logger,
	}
}

// Route は req を受け持つ feature を返す。
func (r *Router) Route(ctx context.Context, req request.Request) feature.Feature {
	for _, rule := range r.rules {
		if rule.match(req) {
			return rule.Feature
		}
	}

	candidates := make([]Candidate, 0, len(r.features))
	for _, f := range r.features {
		candidates = append(candidates, Candidate{Name: f.Name(), Description: f.Description()})
	}

	name, err := r.classifier.Classify(ctx, req, candidates)
	if err != nil {
		r.logger.WarnContext(ctx, "classify request", "error", err)

		return r.fallback
	}

	for _, f := range r.features {
		if f.Name() == name {
			return f
		}
	}

	r.logger.WarnContext(ctx, "classifier returned unknown feature", "name", name)

	return r.fallback
}

// match は req がこのルールに当たるかを返す。
func (rl Rule) match(req request.Request) bool {
	if rl.Source != req.Source {
		return false
	}

	if rl.ChannelID != "" && rl.ChannelID != req.ChannelID {
		return false
	}

	if rl.ParentID != "" && rl.ParentID != req.ParentID {
		return false
	}

	return true
}
