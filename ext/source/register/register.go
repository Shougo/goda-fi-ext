// Package register is the source "register" of goda-fi.vim, as
// ddu-source-register: the registers that are not empty, of the kind "word".
// With params.clipboardHistory, the texts the clipboard had before come
// first, as a clipboard history; a text pasted goes first in it.
package register

import (
	"context"
	_ "embed"
	"strings"

	"github.com/Shougo/goda-fi-ext/ext/kind/word"
	"github.com/Shougo/goda-fi.vim/fi"
	"github.com/Shougo/goda.vim/sdk"
	"github.com/Shougo/goda.vim/sdk/vimscript"
)

// The Vim side of the source (register.vim): goda_fi#source#register#*().
//
//go:embed register.vim
var vimSrc []byte

var script = vimscript.New("autoload/goda_fi/source/register.vim", vimSrc)

type source struct{ p Params }

// New returns the source with p; the source params of the options go over
// them.
func New(p Params) fi.Source { return source{p} }

func (source) Name() string { return "register" }
func (source) Kind() string { return "word" }

// Params are the source params.
type Params struct {
	// ClipboardHistory: the clipboard (the register "+) is kept in a
	// history of this many texts when the source gathers and it is not the
	// last one; they are the first items, the last first ("~: text"). A
	// text pasted (the actions append, insert, feedkeys and yank) goes
	// first in the history, to be used again. 0: no history. The history
	// is kept in Vim while it runs, not in a file.
	ClipboardHistory int `json:"clipboardHistory"`
}

type reg struct {
	Name     string   `json:"name"`
	Contents []string `json:"contents"`
	Type     string   `json:"type"`
}

func (s source) Gather(ctx context.Context, h sdk.Host, a fi.GatherArgs, emit func([]fi.Item) error) error {
	p := s.p
	if err := fi.Decode(a.SourceParams, &p); err != nil {
		return err
	}
	var regs []reg
	if p.ClipboardHistory > 0 {
		raw, err := script.Call(ctx, h, "goda_fi#source#register#_history", p.ClipboardHistory)
		if err != nil {
			return err
		}
		if err := sdk.Decode(raw, &regs); err != nil {
			return err
		}
		for i := range regs {
			regs[i].Name = "~"
		}
	}
	raw, err := script.Call(ctx, h, "goda_fi#source#register#_list")
	if err != nil {
		return err
	}
	var named []reg
	if err := sdk.Decode(raw, &named); err != nil {
		return err
	}
	regs = append(regs, named...)
	items := make([]fi.Item, 0, len(regs))
	for _, r := range regs {
		text := strings.Join(r.Contents, "\n")
		// (The special keys of a macro are not there: the Vim script
		// removed them, where they are bytes.)
		if text == "" {
			continue
		}
		shown := strings.ReplaceAll(text, "\n", `\n`)
		if rs := []rune(shown); len(rs) > 200 {
			shown = string(rs[:200])
		}
		items = append(items, fi.Item{
			Word:       r.Name + ": " + shown,
			Action:     word.ActionData{Text: text, RegType: r.Type},
			Highlights: []fi.Highlight{{Name: "header", HlGroup: "Special", Col: 1, Width: 2}},
		})
	}
	return emit(items)
}

// Actions are those of the kind "word" that use the texts: then the texts go
// first in the history.
func (source) Actions() map[string]fi.Action {
	acts := word.New().Actions()
	out := map[string]fi.Action{}
	for _, name := range []string{"append", "insert", "feedkeys", "yank"} {
		act, ok := acts[name]
		if !ok {
			continue
		}
		run := act.Run
		act.Run = func(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
			res, err := run(ctx, h, a)
			if err != nil {
				return res, err
			}
			var p Params
			if err := fi.Decode(a.SourceParams, &p); err != nil || p.ClipboardHistory <= 0 {
				return res, err
			}
			texts := make([]string, 0, len(a.Items))
			for _, it := range a.Items {
				var ad word.ActionData
				if err := sdk.Decode(it.Action, &ad); err == nil && ad.Text != "" {
					texts = append(texts, ad.Text)
				}
			}
			_, err = script.Call(ctx, h, "goda_fi#source#register#_history_use", texts)
			return res, err
		}
		out[name] = act
	}
	return out
}
