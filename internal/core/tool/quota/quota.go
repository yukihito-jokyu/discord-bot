// Package quota は、外部サービス（検索・本文取得）の使用回数を月ごとに数え、無料枠を超えないようにする。
package quota

import (
	"context"
	"fmt"
	"time"

	"github.com/yukihito-jokyu/discord-bot/internal/core/jst"
)

// Store は使用回数を数える置き場（core/store）。
type Store interface {
	UseQuota(ctx context.Context, key string, limit int) (bool, error)
}

// Counter はサービスごとの月の使用回数を数える。
type Counter struct {
	store  Store
	limits map[string]int
	now    func() time.Time
}

// New は、limits（サービスの名前 → 月の上限）で数える Counter を作る。
func New(store Store, limits map[string]int) *Counter {
	return &Counter{store: store, limits: limits, now: time.Now}
}

// Take は、name の今月の使用回数が上限に届いていなければ1回使ったことにして true を返す。
// 上限が決まっていないサービスは使わせない。
func (c *Counter) Take(ctx context.Context, name string) (bool, error) {
	limit, ok := c.limits[name]
	if !ok || limit <= 0 {
		return false, nil
	}

	month := jst.In(c.now()).Format("2006-01")

	allowed, err := c.store.UseQuota(ctx, name+"-"+month, limit)
	if err != nil {
		return false, fmt.Errorf("take quota %s: %w", name, err)
	}

	return allowed, nil
}
