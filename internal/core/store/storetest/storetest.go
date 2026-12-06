// Package storetest は、テストで本物の PostgreSQL につないだ store を作る。
package storetest

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
)

// New は TEST_DATABASE_URL の PostgreSQL につないだ Store を返す。TEST_DATABASE_URL がなければテストを飛ばす。
// テストごとに別のスキーマを作り、データが混ざらないようにする。テストが終わるとスキーマを消す。
func New(t *testing.T) *store.Store {
	t.Helper()

	url := os.Getenv("TEST_DATABASE_URL") //nolint:forbidigo // テストの道具なので、main.go を通さずに読む
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx := t.Context()
	// 名前の長さの上限（63バイト）に収まるよう、テストの名前ではなくランダムな文字を使う。
	name := "test_" + strings.ToLower(rand.Text())

	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	if _, execErr := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{name}.Sanitize()); execErr != nil {
		t.Fatalf("create schema: %v", execErr)
	}

	s, err := store.New(ctx, url+"&search_path="+name)
	if err != nil {
		t.Fatalf("store.New() error = %v", err)
	}

	t.Cleanup(func() {
		s.Close()

		// t.Context() はもう終わっているので、後片付けには終わらない ctx を使う。
		cleanupCtx := context.WithoutCancel(ctx)

		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+pgx.Identifier{name}.Sanitize()+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}

		if err := admin.Close(cleanupCtx); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	return s
}
