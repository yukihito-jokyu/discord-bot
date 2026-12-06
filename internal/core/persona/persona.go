// Package persona は、Discord に返す文の話し方（mihari の人格）を決める。
package persona

import (
	_ "embed"
)

// Prompt は mihari の話し方を LLM に伝える指示。各 feature の指示の頭に付ける。
//
//go:embed persona.md
var Prompt string

// With は mihari の話し方の指示のあとに、feature ごとの指示を足して返す。
func With(instructions string) string {
	return Prompt + "\n" + instructions
}
