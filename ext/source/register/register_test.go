package register

import (
	"context"
	"testing"

	"github.com/Shougo/goda-fi-ext/ext/kind/word"
	"github.com/Shougo/goda-fi.vim/fi"
	"github.com/Shougo/goda.vim/sdk"
)

// host answers the functions of register.vim: regs for _list, history for
// _history (its max in max).
type host struct {
	regs, history []any
	max           *int
}

func (h host) Meta() sdk.Meta { return sdk.Meta{} }
func (h host) Call(_ context.Context, fn string, args ...any) (any, error) {
	switch fn {
	case "goda_fi#source#register#_list":
		return h.regs, nil
	case "goda_fi#source#register#_history":
		*h.max = args[0].(int)
		return h.history, nil
	}
	return nil, nil
}
func (host) Notify(context.Context, string, ...any) error { return nil }
func (host) Eval(context.Context, string) (any, error)    { return nil, nil }
func (host) Cmd(context.Context, string) error            { return nil }

func gather(t *testing.T, h host, params fi.Params) []fi.Item {
	t.Helper()
	var items []fi.Item
	if err := New(Params{}).Gather(context.Background(), h, fi.GatherArgs{SourceParams: params},
		func(it []fi.Item) error { items = append(items, it...); return nil }); err != nil {
		t.Fatal(err)
	}
	return items
}

func TestGather(t *testing.T) {
	max := -1
	h := host{regs: []any{
		map[string]any{"name": "a", "contents": []any{"あ、一つ。", "考え"}, "type": "V"},
	}, max: &max}
	items := gather(t, h, nil)
	if len(items) != 1 {
		t.Fatalf("%+v", items)
	}
	if a := items[0].Action.(word.ActionData); a.Text != "あ、一つ。\n考え" || a.RegType != "V" {
		t.Errorf("text %q", a.Text)
	}
	if items[0].Word != `a: あ、一つ。\n考え` {
		t.Errorf("word %q", items[0].Word)
	}
	if max != -1 {
		t.Errorf("history asked without params.clipboardHistory: %d", max)
	}
}

func TestGatherHistory(t *testing.T) {
	max := -1
	h := host{
		regs: []any{map[string]any{"name": "+", "contents": []any{"new"}, "type": "v"}},
		history: []any{
			map[string]any{"name": "", "contents": []any{"new"}, "type": "v"},
			map[string]any{"name": "", "contents": []any{"old", ""}, "type": "V"},
		},
		max: &max,
	}
	items := gather(t, h, fi.Params{"clipboardHistory": 50})
	if max != 50 {
		t.Errorf("max %d", max)
	}
	var words []string
	for _, it := range items {
		words = append(words, it.Word)
	}
	want := []string{"~: new", `~: old\n`, "+: new"}
	if len(words) != len(want) {
		t.Fatalf("%q", words)
	}
	for i := range want {
		if words[i] != want[i] {
			t.Errorf("%d: %q, want %q", i, words[i], want[i])
		}
	}
	if a := items[1].Action.(word.ActionData); a.Text != "old\n" || a.RegType != "V" {
		t.Errorf("action %+v", a)
	}
}

// useHost records the calls of the actions.
type useHost struct {
	host
	calls *[]string
	used  *[]string
}

func (h useHost) Call(_ context.Context, fn string, args ...any) (any, error) {
	*h.calls = append(*h.calls, fn)
	if fn == "goda_fi#source#register#_history_use" {
		*h.used = args[0].([]string)
	}
	return nil, nil
}

func TestActionsUseHistory(t *testing.T) {
	actions := func(p Params) map[string]fi.Action { return New(p).(fi.SourceActioner).Actions() }
	acts := actions(Params{})
	for _, name := range []string{"append", "insert", "feedkeys", "yank"} {
		if _, ok := acts[name]; !ok {
			t.Errorf("no action %s", name)
		}
	}
	items := []fi.Item{
		{Word: "~: a", Action: word.ActionData{Text: "a\\nb"}},
		{Word: "~: c", Action: word.ActionData{Text: "c", RegType: "V"}},
	}
	for _, tc := range []struct {
		p      Params
		params fi.Params
		used   []string
	}{
		{Params{}, fi.Params{"clipboardHistory": 10}, []string{"a\\nb", "c"}},
		{Params{}, nil, nil},
		// The params of New.
		{Params{ClipboardHistory: 10}, nil, []string{"a\\nb", "c"}},
		{Params{ClipboardHistory: 10}, fi.Params{"clipboardHistory": 0}, nil},
	} {
		var calls, used []string
		h := useHost{calls: &calls, used: &used}
		if _, err := actions(tc.p)["append"].Run(context.Background(), h, fi.ActionArgs{
			Context: &fi.Context{}, SourceParams: tc.params, Items: items,
		}); err != nil {
			t.Fatal(err)
		}
		if len(calls) == 0 || calls[0] != "goda_fi#kind#word#append" {
			t.Errorf("%v: calls %q", tc.params, calls)
		}
		if len(used) != len(tc.used) || (len(used) > 0 && (used[0] != tc.used[0] || used[1] != tc.used[1])) {
			t.Errorf("%v: used %q, want %q", tc.params, used, tc.used)
		}
	}
}

// TestParams: the field of a Go configuration is the param clipboardHistory.
func TestParams(t *testing.T) {
	var p Params
	if err := fi.Decode(Params{ClipboardHistory: 60}, &p); err != nil || p.ClipboardHistory != 60 {
		t.Errorf("%+v %v", p, err)
	}
	if err := fi.Decode(fi.Params{"history": 1}, &p); err == nil {
		t.Error("the old name history is accepted")
	}
}

func TestNewParams(t *testing.T) {
	max := -1
	h := host{max: &max}
	for _, c := range []struct {
		params fi.Params
		want   int
	}{
		{nil, 30},
		{fi.Params{"clipboardHistory": 10}, 10},
	} {
		max = -1
		if err := New(Params{ClipboardHistory: 30}).Gather(context.Background(), h,
			fi.GatherArgs{SourceParams: c.params},
			func([]fi.Item) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if max != c.want {
			t.Errorf("%v: max %d, want %d", c.params, max, c.want)
		}
	}
}
