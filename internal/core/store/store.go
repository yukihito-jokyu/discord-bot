// Package store は、mihari の状態を PostgreSQL に置く。
// 追う対象（targets）、見た記事（seen）、巡回から bot への新しい記事の受け渡し（articles）、
// 外部サービスの使用回数（quota）を持つ。新しい記事は LISTEN/NOTIFY で bot に知らせる。
package store

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// seenLimit は、対象ごとに覚えておく記事の URL の数。
	seenLimit = 500

	// newArticleChannel は、記事が StatusNew になったことを知らせる NOTIFY の名前。中身は記事の ID。
	newArticleChannel = "new_article"

	// uniqueViolation は、PostgreSQL の一意制約違反のエラーコード。
	uniqueViolation = "23505"

	articleColumns = "id, target_id, target_name, url, title, status, thread_id, error, created_at, updated_at"
)

const (
	// StatusNew は、巡回が見つけて、まだ載せていない記事。
	StatusNew = "new"
	// StatusPosted は、フォーラムに載せた記事。
	StatusPosted = "posted"
	// StatusFailed は、載せられなかった記事。次の巡回で StatusNew に戻す。
	StatusFailed = "failed"
	// StatusPosting は、bot がフォーラムに載せようとしている記事。載ったかどうか分からないまま残ることがあるので、
	// 載せ直しには回さない（二重に載せないため）。
	StatusPosting = "posting"
	// StatusUnsure は、載ったかどうか分からない記事。巡回が古い StatusPosting をこれにし、持ち主に知らせる。
	StatusUnsure = "unsure"
)

var (
	// ErrTargetExists は、同じ ID か URL の対象が既にあることを表す。
	ErrTargetExists = errors.New("target already exists")
	// ErrNotFound は、探したものがないことを表す。
	ErrNotFound = errors.New("not found")
)

//go:embed schema.sql
var schema string

// Target は追う対象。
type Target struct {
	// ID は小文字の英数字とハイフン。見た記事の記録に使うので、登録したあとは変えない。
	ID string `db:"id"`
	// Name はフォーラムのタグになる名前（20文字以内）。
	Name string `db:"name"`
	URL  string `db:"url"`
	// Type は "rss"（RSS か Atom）か "page"（記事の一覧のページ）。
	Type string `db:"type"`
	// LinkPattern は page のときだけ使う、記事のリンクに当たる正規表現。
	LinkPattern string `db:"link_pattern"`
	// Added は登録した日（YYYY-MM-DD）。
	Added string `db:"added"`
}

// Article は巡回が見つけた新しい記事。
type Article struct {
	ID         string    `db:"id"`
	TargetID   string    `db:"target_id"`
	TargetName string    `db:"target_name"`
	URL        string    `db:"url"`
	Title      string    `db:"title"`
	Status     string    `db:"status"`
	ThreadID   string    `db:"thread_id"`
	Error      string    `db:"error"`
	CreatedAt  time.Time `db:"created_at"`
	UpdatedAt  time.Time `db:"updated_at"`
}

// Store は PostgreSQL への読み書きをまとめる。
type Store struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// New は databaseURL の PostgreSQL につなぎ、表がなければ作る。
func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("create postgres pool: %w", err)
	}

	// 引数のない Exec は、複数の文を1つのまとまり（トランザクション）として流す。
	if _, err := pool.Exec(ctx, schema); err != nil {
		pool.Close()

		return nil, fmt.Errorf("create tables: %w", err)
	}

	return &Store{pool: pool, now: time.Now}, nil
}

// Close は PostgreSQL との接続を閉じる。
func (s *Store) Close() {
	s.pool.Close()
}

// ListTargets は追う対象を ID の順に返す。
func (s *Store) ListTargets(ctx context.Context) ([]Target, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, name, url, type, link_pattern, added FROM targets ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}

	targets, err := pgx.CollectRows(rows, pgx.RowToStructByName[Target])
	if err != nil {
		return nil, fmt.Errorf("read targets: %w", err)
	}

	return targets, nil
}

// AddTarget は対象を1件足す。同じ ID か URL の対象があれば ErrTargetExists を返す。
func (s *Store) AddTarget(ctx context.Context, t Target) error {
	_, err := s.pool.Exec(ctx,
		"INSERT INTO targets (id, name, url, type, link_pattern, added) VALUES ($1, $2, $3, $4, $5, $6)",
		t.ID, t.Name, t.URL, t.Type, t.LinkPattern, t.Added)

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return fmt.Errorf("%w: id %s or url %s", ErrTargetExists, t.ID, t.URL)
	}

	if err != nil {
		return fmt.Errorf("add target %s: %w", t.ID, err)
	}

	return nil
}

// SeenURLs は対象の見た記事の URL を新しい順に返す。まだ一度も巡回していなければ、ok に false を返す。
func (s *Store) SeenURLs(ctx context.Context, targetID string) ([]string, bool, error) {
	var urls []string

	err := s.pool.QueryRow(ctx, "SELECT urls FROM seen WHERE target_id = $1", targetID).Scan(&urls)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, fmt.Errorf("get seen %s: %w", targetID, err)
	}

	return urls, true, nil
}

// AddSeen は urls を対象の見た記事に足す。新しいものを前に置き、seenLimit 件を超えた古いものは捨てる。
// urls が空でも、巡回したしるしとして記録を作る。
func (s *Store) AddSeen(ctx context.Context, targetID string, urls []string) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var old []string

		err := tx.QueryRow(ctx, "SELECT urls FROM seen WHERE target_id = $1 FOR UPDATE", targetID).Scan(&old)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("get seen: %w", err)
		}

		merged := make([]string, 0, len(urls)+len(old))

		for _, u := range slices.Concat(urls, old) {
			if !slices.Contains(merged, u) {
				merged = append(merged, u)
			}
		}

		if len(merged) > seenLimit {
			merged = merged[:seenLimit]
		}

		_, err = tx.Exec(ctx,
			"INSERT INTO seen (target_id, urls) VALUES ($1, $2) ON CONFLICT (target_id) DO UPDATE SET urls = $2",
			targetID, merged)
		if err != nil {
			return fmt.Errorf("put seen: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("add seen %s: %w", targetID, err)
	}

	return nil
}

// AddArticle は新しい記事を StatusNew で足し、bot に知らせる。同じ対象の同じ URL が既にあれば、何もしない。
func (s *Store) AddArticle(ctx context.Context, a Article) error {
	now := s.now()

	// 足せたときだけ知らせる。1つの文なので、足すのと知らせるのは一緒に起きる。
	_, err := s.pool.Exec(ctx, `
		WITH added AS (
			INSERT INTO articles (`+articleColumns+`)
			VALUES ($1, $2, $3, $4, $5, $6, '', '', $7, $7)
			ON CONFLICT (id) DO NOTHING
			RETURNING id
		)
		SELECT pg_notify($8, id) FROM added`,
		ArticleID(a.TargetID, a.URL), a.TargetID, a.TargetName, a.URL, a.Title, StatusNew, now, newArticleChannel)
	if err != nil {
		return fmt.Errorf("add article %s: %w", a.URL, err)
	}

	return nil
}

// GetArticle は id の記事を返す。
func (s *Store) GetArticle(ctx context.Context, id string) (Article, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+articleColumns+" FROM articles WHERE id = $1", id)
	if err != nil {
		return Article{}, fmt.Errorf("get article %s: %w", id, err)
	}

	a, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Article])
	if errors.Is(err, pgx.ErrNoRows) {
		return Article{}, fmt.Errorf("%w: article %s", ErrNotFound, id)
	}

	if err != nil {
		return Article{}, fmt.Errorf("read article %s: %w", id, err)
	}

	return a, nil
}

// MarkPosted は記事を載せたことにする。
func (s *Store) MarkPosted(ctx context.Context, id, threadID string) error {
	return s.updateArticle(ctx, id, "status = $3, thread_id = $4, error = ''", StatusPosted, threadID)
}

// MarkFailed は記事を載せられなかったことにする。
func (s *Store) MarkFailed(ctx context.Context, id, reason string) error {
	return s.updateArticle(ctx, id, "status = $3, error = $4", StatusFailed, reason)
}

// ClaimArticle は、StatusNew の記事を StatusPosting にして true を返す。StatusNew でなければ何もせず false を返す。
// フォーラムに載せる直前に呼び、二重に載せないための印にする。
func (s *Store) ClaimArticle(ctx context.Context, id string) (bool, error) {
	// 確かめるのと書き換えるのを1つの文で行うので、同時に呼ばれても true になるのは1回だけ。
	tag, err := s.pool.Exec(ctx,
		"UPDATE articles SET status = $1, updated_at = $2 WHERE id = $3 AND status = $4",
		StatusPosting, s.now(), id, StatusNew)
	if err != nil {
		return false, fmt.Errorf("claim article %s: %w", id, err)
	}

	return tag.RowsAffected() == 1, nil
}

// ExpirePosting は、age より長く StatusPosting のままの記事を StatusUnsure にして返す。
// bot が載せている最中の記事を変えないよう、age は1回の投稿より十分長くする。
func (s *Store) ExpirePosting(ctx context.Context, age time.Duration) ([]Article, error) {
	now := s.now()

	// 確かめるのと書き換えるのを1つの文で行うので、その間に bot が StatusPosted にした記事は変えない。
	rows, err := s.pool.Query(
		ctx,
		"UPDATE articles SET status = $1, updated_at = $2 WHERE status = $3 AND updated_at < $4 "+
			"RETURNING "+articleColumns,
		StatusUnsure,
		now,
		StatusPosting,
		now.Add(-age),
	)
	if err != nil {
		return nil, fmt.Errorf("expire posting articles: %w", err)
	}

	expired, err := pgx.CollectRows(rows, pgx.RowToStructByName[Article])
	if err != nil {
		return nil, fmt.Errorf("read expired articles: %w", err)
	}

	return expired, nil
}

// RequeueFailed は、載せられなかった記事を StatusNew に戻して bot に知らせ、戻した数を返す。
func (s *Store) RequeueFailed(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		WITH requeued AS (
			UPDATE articles SET status = $1, updated_at = $2 WHERE status = $3 RETURNING id
		)
		SELECT pg_notify($4, id) FROM requeued`,
		StatusNew, s.now(), StatusFailed, newArticleChannel)
	if err != nil {
		return 0, fmt.Errorf("requeue failed articles: %w", err)
	}

	return int(tag.RowsAffected()), nil
}

// WatchNewArticles は、記事が StatusNew になるたびに、その ID で fn を呼ぶ。ctx が終わるまで戻らない。
// 起動したときに既にある StatusNew の記事にも fn を呼ぶ。同じ ID で2回呼ぶことがあるので、fn は ClaimArticle で確かめる。
func (s *Store) WatchNewArticles(ctx context.Context, fn func(ctx context.Context, id string)) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	// 先に LISTEN してから今ある記事を読み、その間に足された記事も取りこぼさないようにする。
	if _, listenErr := conn.Exec(ctx, "LISTEN "+newArticleChannel); listenErr != nil {
		return fmt.Errorf("listen: %w", listenErr)
	}

	rows, err := conn.Query(ctx, "SELECT id FROM articles WHERE status = $1 ORDER BY created_at", StatusNew)
	if err != nil {
		return fmt.Errorf("list new articles: %w", err)
	}

	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("read new articles: %w", err)
	}

	for _, id := range ids {
		fn(ctx, id)
	}

	for {
		n, err := conn.Conn().WaitForNotification(ctx)

		// ctx が終わったのは止めるときなので、エラーにしない。
		if ctx.Err() != nil {
			return nil
		}

		if err != nil {
			return fmt.Errorf("wait for new article: %w", err)
		}

		fn(ctx, n.Payload)
	}
}

// UseQuota は、key の使用回数が limit に届いていなければ1つ増やして true を返す。届いていれば false を返す。
func (s *Store) UseQuota(ctx context.Context, key string, limit int) (bool, error) {
	// 確かめるのと増やすのを1つの文で行うので、同時に呼ばれても limit を超えない。届いていれば行が返らない。
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO quota (key, count) SELECT $1, 1 WHERE $2::integer > 0
		ON CONFLICT (key) DO UPDATE SET count = quota.count + 1 WHERE quota.count < $2`,
		key, limit)
	if err != nil {
		return false, fmt.Errorf("use quota %s: %w", key, err)
	}

	return tag.RowsAffected() == 1, nil
}

// ArticleID は、対象と URL から記事の ID を決める。同じ記事を二重に足さないために使う。
func ArticleID(targetID, url string) string {
	sum := sha256.Sum256([]byte(url))

	return targetID + "-" + hex.EncodeToString(sum[:8])
}

// updateArticle は id の記事の set（$3 以降を args で埋める）を書き換え、updated_at を今にする。記事がなければ ErrNotFound を返す。
func (s *Store) updateArticle(ctx context.Context, id, set string, args ...any) error {
	tag, err := s.pool.Exec(ctx,
		"UPDATE articles SET "+set+", updated_at = $2 WHERE id = $1",
		append([]any{id, s.now()}, args...)...)
	if err != nil {
		return fmt.Errorf("update article %s: %w", id, err)
	}

	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: article %s", ErrNotFound, id)
	}

	return nil
}
