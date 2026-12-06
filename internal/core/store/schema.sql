-- mihari の表。起動のたびに流すので、何度流しても同じになるように書く。
-- bot と巡回が同時に起動しても表を作るのがぶつからないよう、先にロックを取る（このまとまりが終わると外れる）。
SELECT pg_advisory_xact_lock(1835100002);

-- 追う対象
CREATE TABLE IF NOT EXISTS targets (
    id text PRIMARY KEY,
    name text NOT NULL,
    url text NOT NULL UNIQUE,
    type text NOT NULL,
    link_pattern text NOT NULL,
    added text NOT NULL
);

-- 対象ごとの見た記事の URL（新しい順）。行があることが、一度は巡回したしるしになる。
CREATE TABLE IF NOT EXISTS seen (
    target_id text PRIMARY KEY,
    urls text[] NOT NULL
);

-- 巡回から bot への新しい記事の受け渡し
CREATE TABLE IF NOT EXISTS articles (
    id text PRIMARY KEY,
    target_id text NOT NULL,
    target_name text NOT NULL,
    url text NOT NULL,
    title text NOT NULL,
    status text NOT NULL,
    thread_id text NOT NULL,
    error text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS articles_status ON articles (status);

-- 外部サービスの使用回数。key はサービスと月（例：exa-2026-12）。
CREATE TABLE IF NOT EXISTS quota (
    key text PRIMARY KEY,
    count integer NOT NULL
);
