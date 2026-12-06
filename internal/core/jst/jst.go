// Package jst は、月の区切りや登録した日に使う日本時間を決める。
package jst

import "time"

// offset は日本時間の時差。コンテナにタイムゾーンのデータがなくても動くよう、固定の時差で持つ。
const offset = 9 * 60 * 60

// In は t を日本時間にする。
func In(t time.Time) time.Time {
	return t.In(time.FixedZone("JST", offset))
}
