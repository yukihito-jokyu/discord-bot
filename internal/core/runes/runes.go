// Package runes は、文字列を文字（rune）の数で扱う。
package runes

// Truncate は s を先頭の n 文字（rune）までにする。
func Truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}

	return s
}
