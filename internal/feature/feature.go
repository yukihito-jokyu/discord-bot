// Package feature は、タスクごとの処理（feature）の形を決める。
// タスクを足すときは、internal/feature/<名前>/ を作り、cmd/mihari/main.go の登録表に1行足す。
package feature

import (
	"context"

	"github.com/yukihito-jokyu/discord-bot/internal/core"
	"github.com/yukihito-jokyu/discord-bot/internal/core/request"
)

// Feature は1つのタスクの処理。
type Feature interface {
	// Name は feature の名前。LLM が振り分けで選ぶときにも使う。
	Name() string
	// Handle は Request を処理し、返すものを返す。
	Handle(ctx context.Context, req request.Request, deps core.Deps) (request.Response, error)
}
