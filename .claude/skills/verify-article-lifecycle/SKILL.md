---
name: verify-article-lifecycle
description: mihari の記事を投稿するまでの流れ（patrol が足す → bot が要約し、posting の印を付けて載せる → posted か failed にする → patrol が failed を戻し、古い posting を unsure にする）を TLA+ で調べ、「1つの記事はフォーラムに1回だけ載る」が破れる順番がないかを確かめる。store の記事の status を書き換えるコード、digest.Handle、patrol.Run、新しい記事の見張り（WatchNewArticles）、bot の入れ替え方を変えるときに使う。
---

# 記事の投稿の流れを確かめる

## 何を確かめているか

- **約束**: 1つの記事は、フォーラムに1回だけ載る（`AtMostOnePost`）。
- **破れたときの害**: 同じ記事の投稿がフォーラムに2つ以上できる。持ち主が気づいて手で消すしかない。

モデルは `ArticleLifecycle.tla`。patrol と bot の動作を1つずつ写し、TLC がすべての順番を調べる。

## 動かし方

```bash
.claude/skills/verify-article-lifecycle/check.sh all
```

5つの cfg を調べて、1行ずつ結果を出す。1つの cfg の出力（破れたときは、破れるまでの最短の順番）を全部見るときは、`check.sh Crash` のように名前を渡す。

- 要るもの: `java`（Homebrew の openjdk で動くことを確かめた）。`tla2tools.jar` は、初回に `check.sh` が v1.7.4 を `~/.cache/tla/` に落とし、sha256 を確かめる。
- かかる時間: 5つで数秒。
- 結果は TLC の出力の文言で決める。TLC は約束が破れても終了コードが 0 のことがあるため。`check.sh` の終了コードは、すべて pass のときだけ 0。

## 今の結果（いつもこうなるはず）

| cfg | 起きうること | 結果 |
|---|---|---|
| `Safe` | 何も壊れない（記事2件） | pass |
| `Crash` | bot が1回落ちて起動し直す（記事1件） | pass |
| `StoreFails` | `MarkPosted` / `MarkFailed` の書き込みが失敗する（記事1件） | pass |
| `Ambiguous` | `CreateForumPost` がエラーを返したのに、実は載っている（記事1件） | pass |
| `All` | 上の3つが全部起き、bot は2回まで落ちる（記事2件） | pass |

これと違う結果が出たら、コードかモデルが変わっている。下の「結果の読み方」へ。

### この約束を守っているしくみ

- bot は、要約が終わって載せる直前に、`ClaimArticle` で記事を `new` から `posting` にする（1つの UPDATE 文で、`new` のときだけ）。`posting` の記事は、bot が起動し直しても渡し直されず、`RequeueFailed` も戻さない。
- `CreateForumPost` のエラーのうち、Discord が 4xx で断ったもの（`discord.ErrRejected`）だけを `failed` にして、翌日載せ直す。時間切れ・通信のエラー・5xx は、載ったかどうか分からないので `posting` のまま残す。
- patrol は、10分より古い `posting` を `ExpirePosting` で `unsure` にし、持ち主に「届いたか分からない」とタイトルと URL を知らせる。`unsure` の記事は二度と自動では載せない。

代わりに起きうること: 載ったか分からない記事は、実は載っていなくても自動では載らない。持ち主がフォーラムを見て確かめる。これは二重に載せないために選んだ（2026-12-03、持ち主が決めた）。

### 直す前に見つかっていたこと（記録）

直す前は、`Crash` と `Ambiguous` が violated だった。

1. 投稿したあと、`MarkPosted` の前に bot が止まると、status が `new` のまま残り、起動し直したときにもう一度載った。
2. `CreateForumPost` が時間切れでエラーを返したのに実は載っていると、`failed` になり、翌日の `RequeueFailed` でもう一度載った。

## 写したコード

モデルの動作と、それが写しているコード。この流れのどれかを変えたら、モデルの対応する動作も変える。

| モデルの動作 | コード |
|---|---|
| `AddArticle` | `internal/core/store/store.go` の `AddArticle`（`INSERT ... ON CONFLICT DO NOTHING` なので、行があれば何もしない。足せたときだけ同じ文で NOTIFY）。呼ぶのは `internal/patrol/patrol.go` の `visit`。見た記事の記録から外れた URL や、`AddSeen` の前に落ちた回の URL でも呼ばれうるので、モデルではいつでも呼べる |
| `Requeue` | `store.go` の `RequeueFailed`（`failed` だけを `new` に戻し、同じ文で NOTIFY）。呼ぶのは `patrol.go` の `Run` の頭 |
| `Expire` | `store.go` の `ExpirePosting`（1つの UPDATE 文で `posting` か確かめて `unsure` にする）。呼ぶのは `patrol.go` の `Run`（`stalePosting` は10分）。モデルでは時間を持たず、いつでも起きうるとする |
| `Pick` | `internal/feature/digest/digest.go` の `Handle` の頭（`GetArticle` して、`StatusNew` でなければ何もしない）。届け方は `store.go` の `WatchNewArticles`（LISTEN/NOTIFY）と、`internal/gateway/article/article.go` の `Run`（1件ずつ順に） |
| `Redeliver` | `store.go` の `WatchNewArticles` は、LISTEN してから今ある `new` を読むので、その間に NOTIFY された記事は2回届く。モデルでは本物より広く、一度でも足された記事はいつでも、どの status でももう一度届きうるとする |
| `SummarizeFailed` | `digest.go` の `Agent.Run`（要約）の失敗。`fail` に進む |
| `Claim` | `digest.go` の `ClaimArticle` の呼び出しと、`store.go` の `ClaimArticle`（1つの UPDATE 文で `new` のときだけ `posting` にする） |
| `PostOK` / `PostRejected` / `PostUnknown` | `digest.go` の `CreateForumPost` とそのエラーの分け方。断られたかどうかは `internal/core/discord/forum.go` の `rejected`（`RESTError` の 4xx） |
| `MarkPosted` | `digest.go` の `Handle` の終わりの `MarkPosted`。status を確かめずに書く。失敗してもエラーを返すだけ |
| `MarkFailed` | `digest.go` の `fail` の `MarkFailed`。status を確かめずに書く。失敗してもログに残すだけ |
| `CrashRestart` | bot の起動し直し。`WatchNewArticles` は起動したときに既にある `new` の記事もすべて渡す |

モデルに入れていない前提:

- bot は同時に1つだけ動く。`deploy/helm/mihari/templates/deployment.yaml` の `replicas: 1` と `strategy: Recreate` による。これを変えるなら、bot を2つにしたモデルが要る。
- patrol が2つ同時に動いても、`AddArticle` と `RequeueFailed` はそれぞれ1つの文なので、モデルでは patrol の動作を1つずつにしている。`cronjob.yaml` は `concurrencyPolicy: Forbid`。
- LISTEN の接続が切れたら、`WatchNewArticles` はエラーで戻り、bot ごと止まって起動し直す（モデルの `CrashRestart`）。つなぎ直しはしない。
- 記事は1件か2件。記事どうしは bot の順番でしかつながらないので、これで足りると見ている。

## 結果の読み方

- **pass のはずの cfg が violated になった**: コードの変更で約束が破れたか、モデルを変え間違えた。出力の `State 1:` からの順番を、上の「写したコード」の表でコードの言葉に読み替える。その順番が本物のコードで起きるなら、コードの問題。起きないなら、モデルの写し間違い。順番を人に見せるときは、pstack の `/statechart` で読む。
- **violated のはずの cfg が pass になった**: 所見が直ったか、モデルが壊れて何も起きなくなった。モデルの動作が起きているか（出力の `distinct states found` が大きく減っていないか）を見る。
- **error**: モデルの書き間違いか、jar を落とせなかった。出力をそのまま読む。
- 所見を直したら、その cfg の期待を pass に変え、上の表と所見の節を書き直す。約束やモデルを弱めて通すことはしない。

## 意図して流れを変えるとき

1. 「写したコード」の表から、変えたコードに当たる動作を探す。
2. モデルの動作を、新しいコードと同じ1つずつの手順に書き換える。コードで1回の書き込みなら、モデルでも1つの動作にする。
3. `check.sh all` を動かし、結果を上の表と比べる。
4. 下の「合わせたコミット」を進める。進めるのは、モデルがそのコミットのコードを写していると確かめたあとだけ。

## 確かめられることを確かめた記録

検査が壊れ方を本当に捕まえるかを、本物のコードを一時的に壊して確かめた（2026-12-03）。どの変更も戻し、元の結果に戻ることを確かめた。

- 直す前のコードで、`store.go` の `AddArticle` を `Create` から `Set`（上書き）に変え、モデルの `AddArticle` の `status[a] = "none"` を外した。`Safe` が violated になった。順番は「載せたあと、patrol がもう一度足した記事が `new` に戻り、もう一度載る」。
- 直したあとのコードで、`digest.go` から `ClaimArticle` の呼び出しを外し、モデルの `Claim` を「status を変えずに投稿へ進む」に変えた。`Crash` と `All` が violated になった。順番は「載せたあと、`MarkPosted` の前に bot が止まり、起動し直してもう一度載る」。

- PostgreSQL に移したあと（2026-12-07）、モデルの `Pick` を「status が `none` でなければ扱う」に、`Claim` を「status を確かめずに `posting` にする」に変えた。5つとも violated になった（2回届いた記事が、もう一度載る）。`Claim` だけを変えたときは pass のままだった。bot は1体なので、`Pick` で `new` を確かめてから `Claim` までの間に、ほかに status を変えるものがないため。

## 合わせたコミット

`e6bc96e` の上の、まだコミットしていない作業ツリー（2026-12-07、store を PostgreSQL に移したあと）。上の表のファイルがコミットされたら、そのコミットで `check.sh all` を動かし、ここをそのコミットに書き換える。
