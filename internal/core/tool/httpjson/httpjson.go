// Package httpjson は、外部サービスの API に頼みを送り、JSON の返事を読む。
package httpjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// maxErrorBody は、失敗したときに読む返事の長さの上限。
const maxErrorBody = 512

// ErrStatus は、API が成功以外の状態を返したことを表す。
var ErrStatus = errors.New("unexpected status")

// Do は req を送り、成功なら返事の JSON を out に読む。失敗なら、状態と返事の頭をエラーにする。
func Do(client *http.Client, req *http.Request, out any) error {
	res, err := client.Do(req) //nolint:gosec // 呼ぶ側が、決まった API の URL（定数）で req を作る
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		msg, err := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
		if err != nil {
			return fmt.Errorf("%w: %d (read body: %w)", ErrStatus, res.StatusCode, err)
		}

		return fmt.Errorf("%w: %d %s", ErrStatus, res.StatusCode, msg)
	}

	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	return nil
}
