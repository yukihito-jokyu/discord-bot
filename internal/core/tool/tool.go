// Package tool は、agent が LLM に使わせるツールの形と、その登録表を決める。
package tool

import (
	"context"
	"encoding/json"
)

// Tool は LLM に使わせる1つのツール。MCP にせず、Go の関数のままツールにする。
type Tool interface {
	// Name はツールの名前。feature が許すツールを選ぶときにも使う。
	Name() string
	// Description は LLM に読ませるツールの説明。
	Description() string
	// Schema は入力の JSON Schema の properties と required。
	Schema() Schema
	// Run は入力を受けてツールを動かし、LLM に返す文字列を返す。
	Run(ctx context.Context, input json.RawMessage) (string, error)
}

// Schema はツールの入力の形。
type Schema struct {
	Properties map[string]any
	Required   []string
}

// Registry は使えるツールの登録表。
type Registry struct {
	tools map[string]Tool
}

// NewRegistry は tools を登録した Registry を作る。
func NewRegistry(tools ...Tool) *Registry {
	r := &Registry{tools: make(map[string]Tool, len(tools))}
	for _, t := range tools {
		r.tools[t.Name()] = t
	}

	return r
}

// Select は names のツールだけを返す。登録されていない名前は飛ばす。
func (r *Registry) Select(names []string) []Tool {
	selected := make([]Tool, 0, len(names))

	for _, name := range names {
		if t, ok := r.tools[name]; ok {
			selected = append(selected, t)
		}
	}

	return selected
}
