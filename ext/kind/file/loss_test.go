package file

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Shougo/goda-fi.vim/fi"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return "(" + err.Error() + ")"
	}
	return string(b)
}

// What the actions replace, or take back, loses no other file.
func TestNothingLost(t *testing.T) {
	force := func() map[string][]any { return map[string][]any{"confirm": {int64(1)}} }
	newRun := func(t *testing.T, names ...string) (*run, func(string) string) {
		root := tree(t, names...)
		return &run{t: t, k: New(Params{}), h: &host{}, root: root},
			func(name string) string { return filepath.Join(root, name) }
	}
	t.Run("copy over itself", func(t *testing.T) {
		r, at := newRun(t, "a.txt")
		r.do("copy", []fi.Item{item(at("a.txt"))}, nil, nil)
		r.do("paste", []fi.Item{item(at("a.txt"))}, nil, force())
		if got := read(t, at("a.txt")); got != "a.txt" {
			t.Errorf("%q", got)
		}
	})
	t.Run("copy over a link to it", func(t *testing.T) {
		r, at := newRun(t, "a.txt", "d/b.txt")
		if err := os.Symlink(at("a.txt"), at("d/a.txt")); err != nil {
			t.Skip(err)
		}
		r.do("copy", []fi.Item{item(at("a.txt"))}, nil, nil)
		r.do("paste", []fi.Item{item(at("d/b.txt"))}, nil, force())
		if got := read(t, at("a.txt")); got != "a.txt" {
			t.Errorf("%q", got)
		}
	})
	t.Run("move over its parent", func(t *testing.T) {
		r, at := newRun(t, "foo/foo/x", "foo/y", "z")
		r.do("move", []fi.Item{item(at("foo/foo"))}, nil, nil)
		r.try("paste", []fi.Item{item(at("z"))}, force())
		if got := files(t, r.root); got != "foo/ foo/foo/ foo/foo/x foo/y z" {
			t.Errorf("%s", got)
		}
	})
	t.Run("move a link over its file", func(t *testing.T) {
		r, at := newRun(t, "a", "d/b")
		if err := os.Symlink(at("a"), at("d/a")); err != nil {
			t.Skip(err)
		}
		r.do("move", []fi.Item{item(at("d/a"))}, nil, nil)
		r.try("paste", []fi.Item{item(at("a"))}, force())
		if got := read(t, at("a")); got != "a" {
			t.Errorf("%q", got)
		}
	})
	t.Run("the name aside is taken", func(t *testing.T) {
		r, at := newRun(t, "a", "a___", "d/a")
		r.do("move", []fi.Item{item(at("a"))}, nil, nil)
		r.do("paste", []fi.Item{item(at("d/a"))}, nil, force())
		if got := files(t, r.root); got != "a___ d/ d/a" || read(t, at("d/a")) != "a" || read(t, at("a___")) != "a___" {
			t.Errorf("%s", got)
		}
	})
	t.Run("rename to a name taken", func(t *testing.T) {
		r, at := newRun(t, "a", "b")
		// Not forced: nothing.
		r.do("rename", []fi.Item{item(at("a"))}, nil, map[string][]any{"cwd_input": {"b"}, "confirm": {int64(4)}})
		if a, b := read(t, at("a")), read(t, at("b")); a != "a" || b != "b" {
			t.Errorf("%q %q", a, b)
		}
		r.do("rename", []fi.Item{item(at("a"))}, nil, map[string][]any{"cwd_input": {"b"}, "confirm": {int64(1)}})
		if got := files(t, r.root); got != "b" || read(t, at("b")) != "a" {
			t.Errorf("forced: %s", got)
		}
	})
	t.Run("underbar taken", func(t *testing.T) {
		r, at := newRun(t, "a", "d/a", "d/a_")
		r.do("copy", []fi.Item{item(at("a"))}, nil, nil)
		r.do("paste", []fi.Item{item(at("d/a"))}, nil, map[string][]any{"confirm": {int64(3), int64(3)}})
		if got := files(t, r.root); got != "a d/ d/a d/a_ d/a__" || read(t, at("d/a_")) != "d/a_" {
			t.Errorf("%s", got)
		}
	})
	t.Run("undo a move, its place taken", func(t *testing.T) {
		r, at := newRun(t, "a", "d/b")
		r.do("move", []fi.Item{item(at("a"))}, nil, nil)
		r.do("paste", []fi.Item{item(at("d/b"))}, nil, nil)
		if err := os.WriteFile(at("a"), []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.try("undo", nil, force())
		if a, b := read(t, at("a")), read(t, at("d/a")); a != "new" || b != "a" {
			t.Errorf("%q %q", a, b)
		}
		// Undone once the place is free.
		os.Remove(at("a"))
		r.do("undo", nil, nil, force())
		if got := files(t, r.root); got != "a d/ d/b" {
			t.Errorf("%s", got)
		}
	})
	t.Run("undo a copy into a directory there", func(t *testing.T) {
		r, at := newRun(t, "x/new", "d/x/old", "d/b")
		r.do("copy", []fi.Item{item(at("x"))}, nil, nil)
		r.do("paste", []fi.Item{item(at("d/b"))}, nil, force())
		r.try("undo", nil, force())
		if got := read(t, at("d/x/old")); got != "d/x/old" {
			t.Errorf("%q", got)
		}
	})
	t.Run("undo a new directory with files", func(t *testing.T) {
		r, at := newRun(t, "a")
		r.do("newDirectory", []fi.Item{item(at("a"))}, nil, map[string][]any{"cwd_input": {"d"}})
		if err := os.WriteFile(at("d/x"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.try("undo", nil, force())
		if got := read(t, at("d/x")); got != "x" {
			t.Errorf("%q", got)
		}
	})
}

// try is do, whose error is not one of the test.
func (r *run) try(name string, items []fi.Item, answers map[string][]any) {
	r.h.answers = answers
	_, _ = r.k.Actions()[name].Run(r.t.Context(), r.h, fi.ActionArgs{
		Context:       &fi.Context{Cwd: r.root, Path: r.root},
		SourceOptions: fi.SourceOptions{Path: r.root},
		Items:         items,
	})
}
