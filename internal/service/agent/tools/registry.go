package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/webapp/go-app/ai-agent/internal/service/dbconn"
	"github.com/webapp/go-app/ai-agent/internal/service/filegen"
	"github.com/webapp/go-app/ai-agent/internal/service/letui"
	"github.com/webapp/go-app/ai-agent/internal/service/llm"
)

// Registry 按名称注册与查找工具。
type Registry struct {
	byName map[string]Tool
	order  []string
}

func NewRegistry(list ...Tool) *Registry {
	r := &Registry{byName: make(map[string]Tool, len(list)), order: make([]string, 0, len(list))}
	for _, t := range list {
		name := t.Name()
		if _, ok := r.byName[name]; ok {
			continue
		}
		r.byName[name] = t
		r.order = append(r.order, name)
	}
	return r
}

func builtin(c *dbconn.Client) []Tool {
	list := []Tool{
		KnowledgeSearch{},
		GenerateFile{},
		LetuiAssistant{},
	}
	if c != nil {
		list = append(list, DBConn{Client: c})
	}
	return list
}

// MergeNames 始终保留 base（通常为 agent.default_tools），再追加 extras 中的名字；去重且保持先后顺序。
func MergeNames(base []string, extras ...[]string) []string {
	seen := make(map[string]struct{}, len(base)+8)
	out := make([]string, 0, len(base)+8)
	add := func(names []string) {
		for _, n := range names {
			if n == "" {
				continue
			}
			if _, ok := seen[n]; ok {
				continue
			}
			seen[n] = struct{}{}
			out = append(out, n)
		}
	}
	add(base)
	for _, extra := range extras {
		add(extra)
	}
	return out
}

// Default 内置工具集（不含业务库）。
func Default() *Registry {
	return NewRegistry(builtin(nil)...)
}

// WithDBConn 内置工具并注册 dbconn。
func WithDBConn(c *dbconn.Client) *Registry {
	return NewRegistry(builtin(c)...)
}

// SetFileStore 把文件生成目录接到 generate_file。store 为空时保持未就绪。
func (r *Registry) SetFileStore(store *filegen.Store) {
	if r == nil || store == nil {
		return
	}
	name := GenerateFile{}.Name()
	if _, ok := r.byName[name]; !ok {
		r.byName[name] = GenerateFile{Store: store}
		r.order = append(r.order, name)
		return
	}
	r.byName[name] = GenerateFile{Store: store}
}

func (r *Registry) currentLetui() LetuiAssistant {
	if r == nil {
		return LetuiAssistant{}
	}
	existing, ok := r.byName[NameLetuiAssistant]
	if !ok {
		return LetuiAssistant{}
	}
	tool, ok := existing.(LetuiAssistant)
	if !ok {
		return LetuiAssistant{}
	}
	return tool
}

func (r *Registry) putLetui(tool LetuiAssistant) {
	if r == nil {
		return
	}
	if _, ok := r.byName[NameLetuiAssistant]; !ok {
		r.order = append(r.order, NameLetuiAssistant)
	}
	r.byName[NameLetuiAssistant] = tool
}

// SetLetuiAnalyze 挂上乐推意图分析实现。analyze 为空时保持未就绪。已有的投递函数会保留。
func (r *Registry) SetLetuiAnalyze(analyze LetuiAnalyzeFunc) {
	if r == nil || analyze == nil {
		return
	}
	tool := r.currentLetui()
	tool.Analyze = analyze
	r.putLetui(tool)
}

// EnsureLetui 在 force 为 true 时保证名单含 letui_assistant。
func EnsureLetui(names []string, force bool) []string {
	if !force {
		return names
	}
	for _, n := range names {
		if n == NameLetuiAssistant {
			return names
		}
	}
	out := make([]string, 0, len(names)+1)
	out = append(out, names...)
	return append(out, NameLetuiAssistant)
}

// SetLetuiSubmit 挂上二段式任务投递。submit 为空时保持原样。已有的意图分析会保留。
func (r *Registry) SetLetuiSubmit(submit func(letui.Job) string) {
	if r == nil || submit == nil {
		return
	}
	tool := r.currentLetui()
	tool.Submit = submit
	r.putLetui(tool)
}

type Info struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (r *Registry) List() []Info {
	if r == nil {
		return nil
	}
	out := make([]Info, 0, len(r.order))
	for _, name := range r.order {
		t := r.byName[name]
		out = append(out, Info{Name: name, Description: t.Spec().Function.Description})
	}
	return out
}

func (r *Registry) Specs(names []string) []llm.ToolSpec {
	out := make([]llm.ToolSpec, 0, len(names))
	for _, n := range names {
		if t, ok := r.byName[n]; ok {
			out = append(out, t.Spec())
		}
	}
	return out
}

func (r *Registry) Exec(ctx context.Context, name string, args string, env *Env) (string, error) {
	t, ok := r.byName[name]
	if !ok {
		return "", fmt.Errorf("未知工具: %s", name)
	}
	return t.Exec(ctx, json.RawMessage(args), env)
}
