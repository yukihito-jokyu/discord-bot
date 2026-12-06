package router_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/router"
)

var errClassify = errors.New("classify failed")

type fakeFeature struct {
	name string
}

func (f fakeFeature) Name() string      { return f.name }
func (fakeFeature) Description() string { return "fake" }
func (fakeFeature) Handle(context.Context, request.Request, core.Deps) (request.Response, error) {
	return request.Response{}, nil
}

type fakeClassifier struct {
	name   string
	err    error
	called bool
}

func (c *fakeClassifier) Classify(context.Context, request.Request, []router.Candidate) (string, error) {
	c.called = true

	return c.name, c.err
}

func TestRoute(t *testing.T) {
	t.Parallel()

	ask := fakeFeature{name: "ask"}
	register := fakeFeature{name: "register"}
	digest := fakeFeature{name: "digest"}
	askarticle := fakeFeature{name: "askarticle"}
	choices := []router.Choice{ask, register}

	rules := []router.Rule{
		{Source: request.SourceArticle, Feature: digest},
		{ParentID: "forum", Feature: askarticle},
		{ChannelID: "request", Feature: register},
	}

	tests := []struct {
		name           string
		req            request.Request
		classifier     *fakeClassifier
		want           string
		wantClassified bool
	}{
		{
			name:       "記事はルールで digest",
			req:        request.Request{Source: request.SourceArticle},
			classifier: &fakeClassifier{},
			want:       "digest",
		},
		{
			name:       "フォーラムのスレッドはルールで askarticle",
			req:        request.Request{ChannelID: "thread", ParentID: "forum"},
			classifier: &fakeClassifier{},
			want:       "askarticle",
		},
		{
			name:       "登録用チャンネルはルールで register",
			req:        request.Request{ChannelID: "request"},
			classifier: &fakeClassifier{},
			want:       "register",
		},
		{
			name:           "ルールに当たらなければ LLM が選ぶ",
			req:            request.Request{ChannelID: "other"},
			classifier:     &fakeClassifier{name: "register"},
			want:           "register",
			wantClassified: true,
		},
		{
			name:           "LLM が失敗したら受け皿",
			req:            request.Request{ChannelID: "other"},
			classifier:     &fakeClassifier{err: errClassify},
			want:           "ask",
			wantClassified: true,
		},
		{
			name:           "LLM が知らない名前を返したら受け皿",
			req:            request.Request{ChannelID: "other"},
			classifier:     &fakeClassifier{name: "unknown"},
			want:           "ask",
			wantClassified: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := router.New(router.Config{
				Features:   choices,
				Fallback:   ask,
				Classifier: tt.classifier,
				Rules:      rules,
				Logger:     slog.New(slog.DiscardHandler),
			})

			got := r.Route(t.Context(), tt.req)
			if got.Name() != tt.want {
				t.Errorf("Route() = %q, want %q", got.Name(), tt.want)
			}

			if tt.classifier.called != tt.wantClassified {
				t.Errorf("classifier called = %v, want %v", tt.classifier.called, tt.wantClassified)
			}
		})
	}
}
