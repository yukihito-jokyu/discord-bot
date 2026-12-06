// Package request は、入り口から feature までを通る共通の Request と Response を決める。
package request

const (
	// SourceMessage は Discord での mihari へのメンション。
	SourceMessage Source = iota
	// SourceArticle は巡回が見つけた新しい記事。
	SourceArticle
)

// Source は Request がどこから来たか。
type Source int

// Request は、入り口で起きた出来事を、共通の層に通す形にしたもの。
type Request struct {
	Source    Source
	GuildID   string
	ChannelID string // 発言のあったチャンネル。スレッドならスレッド
	ParentID  string // スレッドなら親チャンネル。それ以外は空
	MessageID string
	Author    Author
	Text      string // メンションを除いた本文
	ArticleID string // 巡回が見つけた記事の ID（SourceArticle のときだけ）
}

// Author は Request を送った人。
type Author struct {
	ID      string
	Name    string   // サーバーでの表示名
	RoleIDs []string // 持ち主の確認に使う
}

// Response は、Request に対して返すもの。
type Response struct {
	ChannelID string // 返す先
	Text      string // 空なら何も返さない
}
