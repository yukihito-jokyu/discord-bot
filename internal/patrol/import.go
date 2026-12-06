package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yukihito-jokyu/discord-bot/internal/core/store"
)

// watchFile は今の watch-bot の config/watch.json の形。
type watchFile struct {
	Targets []watchTarget `json:"targets"`
}

type watchTarget struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Type        string `json:"type"`
	LinkPattern string `json:"link_pattern"` //nolint:tagliatelle // 今の watch.json の名前に合わせる
	Added       string `json:"added"`
}

// Import は、今の watch-bot の config/watch.json（watchJSON）と seen.json（seenJSON）を store に入れる。
// 既にある対象は飛ばす。見た記事は足すので、二重に載せることはない。
func Import(ctx context.Context, s Store, watchJSON, seenJSON []byte) (int, error) {
	var w watchFile
	if err := json.Unmarshal(watchJSON, &w); err != nil {
		return 0, fmt.Errorf("decode watch.json: %w", err)
	}

	var seen map[string][]string
	if err := json.Unmarshal(seenJSON, &seen); err != nil {
		return 0, fmt.Errorf("decode seen.json: %w", err)
	}

	added := 0

	for _, t := range w.Targets {
		err := s.AddTarget(ctx, store.Target{
			ID: t.ID, Name: t.Name, URL: t.URL, Type: t.Type, LinkPattern: t.LinkPattern, Added: t.Added,
		})

		switch {
		case errors.Is(err, store.ErrTargetExists):
		case err != nil:
			return added, fmt.Errorf("add target %s: %w", t.ID, err)
		default:
			added++
		}

		urls, ok := seen[t.ID]
		if !ok {
			continue
		}

		if err := s.AddSeen(ctx, t.ID, urls); err != nil {
			return added, fmt.Errorf("add seen %s: %w", t.ID, err)
		}
	}

	return added, nil
}
