// Package secret は、API キーなどの設定を環境変数から読む。
// 手元では op run が 1Password から渡し、GKE では ESO が Secret Manager の JSON を Secret にして渡す。
package secret

import (
	"errors"
	"fmt"
	"slices"
)

// ErrMissing は、必要な設定が見つからなかったことを表す。
var ErrMissing = errors.New("missing settings")

// Load は、required と optional の名前の設定を getenv（環境変数）から読む。
// required が1つでも空なら、空だったものをまとめてエラーにする。optional は空のままでよい。
func Load(getenv func(string) string, required, optional []string) (map[string]string, error) {
	values := make(map[string]string, len(required)+len(optional))

	var missing []string

	for i, name := range slices.Concat(required, optional) {
		v := getenv(name)
		if v == "" && i < len(required) {
			missing = append(missing, name)

			continue
		}

		values[name] = v
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: %v", ErrMissing, missing)
	}

	return values, nil
}
