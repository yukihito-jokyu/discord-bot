// Package weburl は、mihari が取りに行ってよい URL かを確かめる。
package weburl

import "net/url"

// Valid は s が http か https の URL なら true を返す。
func Valid(s string) bool {
	u, err := url.Parse(s)

	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}
