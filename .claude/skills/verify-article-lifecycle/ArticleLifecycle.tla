---------------------------- MODULE ArticleLifecycle ----------------------------
\* 記事を投稿するまでの流れのモデル。patrol と bot が、PostgreSQL の記事の status を書き換える。
\* 各動作が、どのコードを写したものかは SKILL.md の「写したコード」に書いてある。
EXTENDS Naturals, FiniteSets

CONSTANTS
    Articles,    \* 記事の ID の集まり
    Crash,       \* TRUE なら、bot がどの時点でも落ちて、起動し直すことがある
    MaxCrashes,  \* bot が落ちる回数の上限（状態を有限にするため）
    StoreFails,  \* TRUE なら、MarkPosted と MarkFailed の書き込みが失敗することがある
    Ambiguous    \* TRUE なら、CreateForumPost がエラーを返しても、実は投稿が載っていることがある

VARIABLES
    status,   \* 記事ごとの articles の status。"none" はまだ行がないこと
    posts,    \* 記事ごとに、フォーラムに載った投稿の数
    queue,    \* WatchNewArticles がまだ bot に渡していない記事
    pc,       \* bot の Handle がどこまで進んだか
    cur,      \* bot が今扱っている記事
    crashes   \* bot が落ちた回数

vars == <<status, posts, queue, pc, cur, crashes>>

None == "none"

TypeOK ==
    /\ status \in [Articles -> {"none", "new", "posting", "posted", "failed", "unsure"}]
    /\ posts \in [Articles -> Nat]
    /\ queue \subseteq Articles
    /\ pc \in {"idle", "summarizing", "posting", "marking", "failing"}
    /\ cur \in Articles \cup {None}
    /\ crashes \in 0..MaxCrashes

Init ==
    /\ status = [a \in Articles |-> "none"]
    /\ posts = [a \in Articles |-> 0]
    /\ queue = {}
    /\ pc = "idle"
    /\ cur = None
    /\ crashes = 0

\* ---- patrol ----

\* store.AddArticle: INSERT ... ON CONFLICT DO NOTHING なので、行がもうあれば何もしない。足せたときだけ同じ文で NOTIFY する。
\* patrol は、見た記事の記録（seenLimit 件）から外れた URL や、AddSeen の前に落ちた回の URL を、
\* もう一度足そうとすることがあるので、どの記事にも何度でも呼ばれうる。
AddArticle(a) ==
    /\ status[a] = "none"
    /\ status' = [status EXCEPT ![a] = "new"]
    /\ queue' = queue \cup {a}
    /\ UNCHANGED <<posts, pc, cur, crashes>>

\* store.RequeueFailed: failed の記事を new に戻し、同じ文で NOTIFY する。
Requeue(a) ==
    /\ status[a] = "failed"
    /\ status' = [status EXCEPT ![a] = "new"]
    /\ queue' = queue \cup {a}
    /\ UNCHANGED <<posts, pc, cur, crashes>>

\* store.ExpirePosting: 古い posting を unsure にする（1つの UPDATE 文で posting か確かめて書き換える）。
\* 「古い」は時間で決まるが、モデルでは bot が載せている最中も含めて、いつでも起きうるとする。
Expire(a) ==
    /\ status[a] = "posting"
    /\ status' = [status EXCEPT ![a] = "unsure"]
    /\ UNCHANGED <<posts, queue, pc, cur, crashes>>

\* ---- bot（gateway/article が1件ずつ順に digest.Handle を呼ぶ）----

\* digest.Handle の頭: GetArticle して、status が new でなければ何もしない。
Pick(a) ==
    /\ pc = "idle"
    /\ a \in queue
    /\ queue' = queue \ {a}
    /\ IF status[a] = "new"
          THEN /\ pc' = "summarizing" /\ cur' = a
          ELSE UNCHANGED <<pc, cur>>
    /\ UNCHANGED <<status, posts, crashes>>

\* 要約（Agent.Run）が失敗したら fail に進む。
SummarizeFailed ==
    /\ pc = "summarizing"
    /\ pc' = "failing"
    /\ UNCHANGED <<status, posts, queue, cur, crashes>>

\* store.ClaimArticle: 1つの UPDATE 文で、new のときだけ posting にする。new でなければ何もしない。
Claim ==
    /\ pc = "summarizing"
    /\ IF status[cur] = "new"
          THEN /\ status' = [status EXCEPT ![cur] = "posting"]
               /\ pc' = "posting"
               /\ UNCHANGED cur
          ELSE /\ pc' = "idle" /\ cur' = None
               /\ UNCHANGED status
    /\ UNCHANGED <<posts, queue, crashes>>

\* CreateForumPost が載せた。
PostOK ==
    /\ pc = "posting"
    /\ posts' = [posts EXCEPT ![cur] = @ + 1]
    /\ pc' = "marking"
    /\ UNCHANGED <<status, queue, cur, crashes>>

\* Discord が断った（4xx、ErrRejected）。載っていない。fail に進む。
PostRejected ==
    /\ pc = "posting"
    /\ pc' = "failing"
    /\ UNCHANGED <<status, posts, queue, cur, crashes>>

\* 時間切れ、通信のエラー、5xx。Handle は posting のまま残して終わる。
\* Ambiguous なら、実は載っていることがある。
PostUnknown ==
    /\ pc = "posting"
    /\ \/ UNCHANGED posts
       \/ Ambiguous /\ posts' = [posts EXCEPT ![cur] = @ + 1]
    /\ pc' = "idle" /\ cur' = None
    /\ UNCHANGED <<status, queue, crashes>>

\* store.MarkPosted（status を確かめずに posted にする）。失敗したら status はそのまま。
MarkPosted ==
    /\ pc = "marking"
    /\ \/ status' = [status EXCEPT ![cur] = "posted"]
       \/ StoreFails /\ UNCHANGED status
    /\ pc' = "idle" /\ cur' = None
    /\ UNCHANGED <<posts, queue, crashes>>

\* digest.fail の store.MarkFailed（status を確かめずに failed にする）。失敗してもログに残すだけ。
MarkFailed ==
    /\ pc = "failing"
    /\ \/ status' = [status EXCEPT ![cur] = "failed"]
       \/ StoreFails /\ UNCHANGED status
    /\ pc' = "idle" /\ cur' = None
    /\ UNCHANGED <<posts, queue, crashes>>

\* WatchNewArticles は、LISTEN してから今ある new を読むので、その間に NOTIFY された記事は2回届く。
\* いつ届くかは限らず、届いたときの status も限らないとして、一度でも足された記事はいつでももう一度届きうるとする
\* （本物より広く取っている）。
Redeliver(a) ==
    /\ status[a] # "none"
    /\ queue' = queue \cup {a}
    /\ UNCHANGED <<status, posts, pc, cur, crashes>>

\* bot が落ちて起動し直す。WatchNewArticles は、起動したときに既にある new の記事をすべて渡す。
CrashRestart ==
    /\ Crash
    /\ crashes < MaxCrashes
    /\ crashes' = crashes + 1
    /\ pc' = "idle" /\ cur' = None
    /\ queue' = {a \in Articles : status[a] = "new"}
    /\ UNCHANGED <<status, posts>>

Next ==
    \/ \E a \in Articles : AddArticle(a) \/ Requeue(a) \/ Expire(a) \/ Pick(a) \/ Redeliver(a)
    \/ SummarizeFailed \/ Claim \/ PostOK \/ PostRejected \/ PostUnknown
    \/ MarkPosted \/ MarkFailed
    \/ CrashRestart

Spec == Init /\ [][Next]_vars

\* 約束: 1つの記事は、フォーラムに1回だけ載る。
AtMostOnePost == \A a \in Articles : posts[a] <= 1

\* 投稿の数が増え続けると状態が有限にならないので、2回目が載ったところで調べるのをやめる。
PostsBound == \A a \in Articles : posts[a] <= 2
================================================================================
