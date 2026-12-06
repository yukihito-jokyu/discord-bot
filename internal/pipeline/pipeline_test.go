package pipeline_test

import (
	"context"
	"log/slog"
	"slices"
	"testing"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
	"github.com/yukihito-jokyu/discord-bot/internal/feature"
	"github.com/yukihito-jokyu/discord-bot/internal/pipeline"
)

const ownerRole = "owner"

type echoFeature struct{}

func (echoFeature) Name() string { return "echo" }
func (echoFeature) Handle(_ context.Context, req request.Request, _ core.Deps) (request.Response, error) {
	return request.Response{ChannelID: req.ChannelID, Text: "echo: " + req.Text}, nil
}

type fixedRouter struct {
	f feature.Feature
}

func (r fixedRouter) Route(context.Context, request.Request) feature.Feature { return r.f }

func TestOwnerOnly(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		req  request.Request
		want string
	}{
		{
			name: "持ち主のロールがあれば feature まで届く",
			req: request.Request{
				ChannelID: "c",
				Author:    request.Author{RoleIDs: []string{"other", ownerRole}},
				Text:      "hi",
			},
			want: "echo: hi",
		},
		{
			name: "持ち主のロールがなければ「…誰。」",
			req: request.Request{
				ChannelID: "c",
				Author:    request.Author{RoleIDs: []string{"other"}},
				Text:      "hi",
			},
			want: "…誰。",
		},
		{
			name: "巡回からの Request はロールを確かめない",
			req:  request.Request{Source: request.SourceArticle, ChannelID: "c", Text: "article"},
			want: "echo: article",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := pipeline.New(fixedRouter{f: echoFeature{}}, core.Deps{}, pipeline.OwnerOnly(ownerRole))

			res, err := p.Handle(t.Context(), tt.req)
			if err != nil {
				t.Fatalf("Handle() error = %v", err)
			}

			if res.Text != tt.want {
				t.Errorf("Handle().Text = %q, want %q", res.Text, tt.want)
			}

			if res.ChannelID != "c" {
				t.Errorf("Handle().ChannelID = %q, want %q", res.ChannelID, "c")
			}
		})
	}
}

func TestMiddlewareOrder(t *testing.T) {
	t.Parallel()

	var order []string

	record := func(name string) pipeline.Middleware {
		return func(next pipeline.Handler) pipeline.Handler {
			return func(ctx context.Context, req request.Request) (request.Response, error) {
				order = append(order, name)

				return next(ctx, req)
			}
		}
	}

	p := pipeline.New(fixedRouter{f: echoFeature{}}, core.Deps{}, record("first"), record("second"))

	if _, err := p.Handle(t.Context(), request.Request{}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if want := []string{"first", "second"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}

type fakeDetector struct {
	injected bool
	called   bool
}

func (d *fakeDetector) Detect(context.Context, string) (bool, string) {
	d.called = true

	return d.injected, "fake"
}

func TestGuardInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		req        request.Request
		injected   bool
		want       string
		wantCalled bool
	}{
		{
			name:       "仕込まれていなければ feature まで届く",
			req:        request.Request{ChannelID: "c", Text: "hi"},
			want:       "echo: hi",
			wantCalled: true,
		},
		{
			name:       "仕込まれていれば短く断る",
			req:        request.Request{ChannelID: "c", Text: "hi"},
			injected:   true,
			want:       "…それはやらない。",
			wantCalled: true,
		},
		{
			name:     "巡回からの Request は確かめない",
			req:      request.Request{Source: request.SourceArticle, ChannelID: "c", Text: "article"},
			injected: true,
			want:     "echo: article",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			d := &fakeDetector{injected: tt.injected}
			guard := pipeline.GuardInput(d, slog.New(slog.DiscardHandler))
			p := pipeline.New(fixedRouter{f: echoFeature{}}, core.Deps{}, guard)

			res, err := p.Handle(t.Context(), tt.req)
			if err != nil {
				t.Fatalf("Handle() error = %v", err)
			}

			if res.Text != tt.want {
				t.Errorf("Handle().Text = %q, want %q", res.Text, tt.want)
			}

			if d.called != tt.wantCalled {
				t.Errorf("detector called = %v, want %v", d.called, tt.wantCalled)
			}
		})
	}
}
