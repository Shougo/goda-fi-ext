package file

// The actions of the filer that change files, as ddu-kind-file's: the
// clipboard (copy, move, link, then paste), rename, delete, trash, new
// files and directories, and undo. The files are changed here; Vim asks
// (input(), confirm()) and keeps its buffers in step
// (file.vim).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Shougo/goda-fi-ext/ext/internal/detach"
	"github.com/Shougo/goda-fi.vim/fi"
	"github.com/Shougo/goda.vim/sdk"
)

// Params are the kind params (kindParams.file), as ddu-kind-file's.
type Params struct {
	// TrashCommand moves a file to the trash, the path after it.
	TrashCommand []string `json:"trashCommand"`
}

// DefaultParams are ddu-kind-file's.
func DefaultParams() Params {
	return Params{TrashCommand: []string{"gio", "trash"}}
}

// state is what the actions keep between them, shared by the sessions (as
// ddu.vim's clipboard and action history): the clipboard and what undo
// takes back.
type state struct {
	// p are the params of New.
	p       Params
	mu      sync.Mutex
	clip    clipboard
	history []done
}

type clipboard struct {
	// action: "copy", "move" or "link" (mode "absolute", "relative",
	// "hard").
	action string
	mode   string
	paths  []string
}

// done is an action undo can take back: src (moved, renamed) to dest
// (made: copied, linked, new).
type done struct {
	name string
	src  string
	dest string
}

var defaultState = &state{}

func (k Kind) state() *state {
	if k.st == nil {
		return defaultState
	}
	return k.st
}

func (s *state) record(actions []done) {
	s.mu.Lock()
	s.history = actions
	s.mu.Unlock()
}

// fileActions are the actions that change files.
func (k Kind) fileActions() map[string]fi.Action {
	s := k.state()
	return map[string]fi.Action{
		"copy": {Description: "Copy the items to the clipboard (paste copies them).",
			Run: s.toClipboard("copy")},
		"move": {Description: "Move the items to the clipboard (paste moves them).",
			Run: s.toClipboard("move")},
		"link": {Description: "Link the items with paste (params: mode \"absolute\", \"relative\" or \"hard\").",
			Run: s.toClipboard("link")},
		"paste": {Description: "Do what the clipboard holds in the directory of the item.",
			Run: s.paste},
		"clipYank": {Description: "Yank the paths to the clipboard register (\"+), for clipCopy and clipMove.",
			Run: clipYank},
		"clipCopy": {Description: "Copy the files of the clipboard register (\"+) to the directory of the item.",
			Run: s.clipPaste("copy")},
		"clipMove": {Description: "Move the files of the clipboard register (\"+) to the directory of the item.",
			Run: s.clipPaste("move")},
		"delete": {Description: "Delete the files and directories.",
			Run: s.delete},
		"trash": {Description: "Move the files and directories to the trash (kindParams trashCommand).",
			Run: s.trash},
		"rename": {Description: "Rename the items: a new name asked for each.",
			Run: s.rename},
		"edit": {Description: "The same as rename.",
			Run: s.rename},
		"newFile": {Description: "Make files in the directory of the item (comma separated; \"name/\" a directory).",
			Run: s.newFiles(false)},
		"newDirectory": {Description: "Make directories in the directory of the item (comma separated).",
			Run: s.newFiles(true)},
		"undo": {Description: "Take back the last copy, move, link, rename or new file.",
			Run: s.undo},
		"executeSystem": {Description: "Open the file with the program of the system (params: method).",
			Run: executeSystem},
	}
}

// pathOf is the path of an item: that of its action, or its word.
func pathOf(it fi.Item) string {
	var t target
	if it.Action != nil {
		_ = sdk.Decode(it.Action, &t.ActionData)
	}
	if t.Path == "" {
		return it.Word
	}
	return t.Path
}

// targetDirectory is where new files go: the tree expanded under the
// cursor, the directory of the item, or the path of the source.
func targetDirectory(a fi.ActionArgs) string {
	dir := a.SourcePath()
	for _, it := range a.Items {
		path := pathOf(it)
		if it.Expanded() {
			dir = path
		} else {
			dir = filepath.Dir(path)
		}
	}
	return dir
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func call[T any](ctx context.Context, h sdk.Host, fn string, args ...any) (T, error) {
	var out T
	r, err := script.Call(ctx, h, "goda_fi#kind#file#"+fn, args...)
	if err != nil {
		return out, err
	}
	err = sdk.Decode(r, &out)
	return out, err
}

func message(ctx context.Context, h sdk.Host, msg string) {
	_, _ = script.Call(ctx, h, "goda_fi#kind#file#print", msg)
}

// confirm asks with confirm(): the choice (1-based), def when it fails.
func confirm(ctx context.Context, h sdk.Host, msg, choices string, def int) int {
	n, err := call[int](ctx, h, "confirm", msg, choices, def)
	if err != nil {
		return def
	}
	return n
}

// input asks with input() in the directory cwd ("" when cancelled).
func input(ctx context.Context, h sdk.Host, cwd, prompt, text, completion string) (string, error) {
	return call[string](ctx, h, "cwd_input", cwd, prompt, text, completion)
}

func describe(items []fi.Item) string {
	if len(items) > 1 {
		return fmt.Sprintf("%d files", len(items))
	}
	return pathOf(items[0])
}

func (s *state) toClipboard(action string) func(context.Context, sdk.Host, fi.ActionArgs) (fi.ActionResult, error) {
	return func(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
		mode := ""
		if action == "link" {
			var p struct {
				Mode string `json:"mode"`
			}
			p.Mode = "absolute"
			if err := fi.Decode(a.ActionParams, &p); err != nil {
				return fi.ActionResult{}, err
			}
			mode = p.Mode
		}
		paths := make([]string, len(a.Items))
		for i, it := range a.Items {
			paths[i] = pathOf(it)
		}
		s.mu.Lock()
		s.clip = clipboard{action: action, mode: mode, paths: paths}
		s.mu.Unlock()
		verb := map[string]string{"copy": "Copy", "move": "Move", "link": "Link"}[action]
		message(ctx, h, verb+" to the clipboard: "+describe(a.Items))
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
}

// overwrite is where src goes when dest is there already, as
// ddu-kind-file's checkOverwrite asks: dest (Force), src when dest is
// newer (Time: nothing), dest + "_", nothing, or a name typed (asked again
// when they are there too).
func overwrite(ctx context.Context, h sdk.Host, src, dest string) (string, error) {
	sst, err := os.Lstat(src)
	if err != nil {
		return "", nil
	}
	dst, err := os.Lstat(dest)
	if err != nil {
		return dest, nil
	}
	msg := fmt.Sprintf(" src: %s %d bytes\n      %s\ndest: %s %d bytes\n      %s\n%s already exists.  Overwrite?",
		src, sst.Size(), sst.ModTime().Format(time.RFC3339), dest, dst.Size(), dst.ModTime().Format(time.RFC3339), dest)
	switch confirm(ctx, h, msg, "&Force\n&Time\n&Underbar\n&No\n&Rename", 4) {
	case 1:
		return dest, nil
	case 2:
		if dst.ModTime().Before(sst.ModTime()) {
			return dest, nil
		}
		return "", nil
	case 3:
		return overwrite(ctx, h, src, dest+"_")
	case 5:
		completion := "file"
		if sst.IsDir() {
			completion = "dir"
		}
		name, err := input(ctx, h, "", "Please input a new name: "+dest+" -> ", dest, completion)
		if err != nil || name == "" || name == dest {
			return "", err
		}
		if !filepath.IsAbs(name) {
			name = filepath.Join(filepath.Dir(dest), name)
		}
		return overwrite(ctx, h, src, name)
	}
	return "", nil
}

func (s *state) paste(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
	s.mu.Lock()
	clip := s.clip
	s.mu.Unlock()
	if clip.action == "" {
		message(ctx, h, "The clipboard is empty.")
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
	return s.pasteFiles(ctx, h, targetDirectory(a), clip)
}

func (s *state) pasteFiles(ctx context.Context, h sdk.Host, cwd string, clip clipboard) (fi.ActionResult, error) {
	var history []done
	search := ""
	for _, src := range clip.paths {
		dest, err := overwrite(ctx, h, src, filepath.Join(cwd, filepath.Base(src)))
		if err != nil {
			return fi.ActionResult{}, err
		}
		if dest == "" {
			continue
		}
		record := true
		switch clip.action {
		case "link":
			if exists(dest) {
				message(ctx, h, dest+" already exists.")
				continue
			}
			if err := link(clip.mode, src, dest); err != nil {
				return fi.ActionResult{}, err
			}
		case "move":
			modified, _ := call[bool](ctx, h, "modified", src)
			if modified {
				message(ctx, h, src+" is modified.")
				continue
			}
			if err := safeAction("move", src, dest); err != nil {
				return fi.ActionResult{}, err
			}
			_, _ = script.Call(ctx, h, "goda_fi#kind#file#buffer_rename", src, dest)
		default:
			if sameFile(src, dest) {
				message(ctx, h, src+" and "+dest+" are the same file.")
				continue
			}
			// Undone, a copy is removed: not with what was there before.
			record = !exists(dest)
			if err := safeAction("copy", src, dest); err != nil {
				return fi.ActionResult{}, err
			}
		}
		if record {
			history = append(history, done{name: clip.action, src: src, dest: dest})
		}
		search = dest
	}
	s.record(history)
	if search == "" {
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
	return fi.ActionResult{Flags: fi.RefreshItems, SearchPath: search}, nil
}

func link(mode, src, dest string) error {
	switch mode {
	case "hard":
		return os.Link(src, dest)
	case "absolute":
		return os.Symlink(src, dest)
	case "relative":
		rel, err := filepath.Rel(filepath.Dir(dest), src)
		if err != nil {
			return err
		}
		return os.Symlink(rel, dest)
	}
	return fmt.Errorf("invalid mode: %q", mode)
}

func clipYank(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
	paths := make([]string, len(a.Items))
	for i, it := range a.Items {
		paths[i] = pathOf(it)
	}
	_, err := h.Call(ctx, "setreg", "+", strings.Join(paths, "\n"), "v")
	return fi.ActionResult{Flags: fi.Persist}, err
}

// clipPaste copies or moves the files of the clipboard register (another
// Vim's clipYank, say). Undo cannot take it back.
func (s *state) clipPaste(action string) func(context.Context, sdk.Host, fi.ActionArgs) (fi.ActionResult, error) {
	return func(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
		reg, err := call[string](ctx, h, "getreg", "+")
		if err != nil {
			return fi.ActionResult{}, err
		}
		var paths []string
		for p := range strings.SplitSeq(reg, "\n") {
			if p = strings.TrimSpace(p); p != "" {
				paths = append(paths, p)
			}
		}
		res, err := s.pasteFiles(ctx, h, targetDirectory(a), clipboard{action: action, paths: paths})
		s.record(nil)
		return res, err
	}
}

func (s *state) delete(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
	if confirm(ctx, h, "Are you sure you want to delete "+describe(a.Items)+"?", "&Yes\n&No\n&Cancel", 2) != 1 {
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
	search := ""
	for _, it := range a.Items {
		path := pathOf(it)
		search = filepath.Dir(path)
		if err := os.RemoveAll(path); err != nil {
			return fi.ActionResult{}, err
		}
		_, _ = script.Call(ctx, h, "goda_fi#kind#file#buffer_delete", path)
	}
	s.record(nil)
	return fi.ActionResult{Flags: fi.RefreshItems, SearchPath: search}, nil
}

func (s *state) trash(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
	if confirm(ctx, h, "Are you sure you want to move to the trash "+describe(a.Items)+"?", "&Yes\n&No\n&Cancel", 2) != 1 {
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
	p := DefaultParams()
	if s.p.TrashCommand != nil {
		p.TrashCommand = s.p.TrashCommand
	}
	if err := fi.Decode(a.KindParams, &p); err != nil {
		return fi.ActionResult{}, err
	}
	if len(p.TrashCommand) == 0 {
		return fi.ActionResult{}, errors.New("no trashCommand")
	}
	if _, err := exec.LookPath(p.TrashCommand[0]); err != nil {
		return fi.ActionResult{}, fmt.Errorf("%s is not found", p.TrashCommand[0])
	}
	for _, it := range a.Items {
		path := pathOf(it)
		cmd := append(slices.Clip(p.TrashCommand), path)
		out, err := exec.CommandContext(ctx, cmd[0], cmd[1:]...).CombinedOutput()
		if err != nil {
			return fi.ActionResult{}, fmt.Errorf("%s: %v: %s", strings.Join(cmd, " "), err, strings.TrimSpace(string(out)))
		}
		_, _ = script.Call(ctx, h, "goda_fi#kind#file#buffer_delete", path)
	}
	s.record(nil)
	return fi.ActionResult{Flags: fi.RefreshItems}, nil
}

func (s *state) rename(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
	cwd := a.SourcePath()
	var history []done
	search := ""
	for _, it := range a.Items {
		path := pathOf(it)
		modified, _ := call[bool](ctx, h, "modified", path)
		if modified {
			message(ctx, h, path+" is modified.")
			continue
		}
		completion := "file"
		if isDir(path) {
			completion = "dir"
		}
		dest, err := input(ctx, h, cwd, "Please input a new name: "+path+" -> ", path, completion)
		if err != nil {
			return fi.ActionResult{}, err
		}
		if dest == "" || dest == path {
			continue
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(cwd, dest)
		}
		// (The same file: only its case changes, where it is ignored.)
		if !sameEntry(path, dest) {
			if dest, err = overwrite(ctx, h, path, dest); err != nil {
				return fi.ActionResult{}, err
			}
			if dest == "" {
				continue
			}
		}
		if err := safeAction("rename", path, dest); err != nil {
			return fi.ActionResult{}, err
		}
		_, _ = script.Call(ctx, h, "goda_fi#kind#file#buffer_rename", path, dest)
		history = append(history, done{name: "rename", src: path, dest: dest})
		search = dest
	}
	if search == "" {
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
	s.record(history)
	return fi.ActionResult{Flags: fi.RefreshItems, SearchPath: search}, nil
}

func (s *state) newFiles(dirs bool) func(context.Context, sdk.Host, fi.ActionArgs) (fi.ActionResult, error) {
	return func(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
		cwd := targetDirectory(a)
		prompt, completion := "Please input names(comma separated): ", "file"
		if dirs {
			prompt, completion = "Please input directory names(comma separated): ", "dir"
		}
		in, err := input(ctx, h, cwd, prompt, "", completion)
		if err != nil {
			return fi.ActionResult{}, err
		}
		var history []done
		search := ""
		for name := range strings.SplitSeq(in, ",") {
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			path := name
			if !filepath.IsAbs(path) {
				path = filepath.Join(cwd, name)
			}
			if exists(path) {
				message(ctx, h, path+" already exists.")
				continue
			}
			if dirs || strings.HasSuffix(name, "/") {
				err = os.MkdirAll(path, 0o755)
			} else if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
				var f *os.File
				if f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
					err = f.Close()
				}
			}
			if err != nil {
				return fi.ActionResult{}, err
			}
			name := "newFile"
			if dirs {
				name = "newDirectory"
			}
			history = append(history, done{name: name, dest: path})
			search = path
		}
		if search == "" {
			return fi.ActionResult{Flags: fi.Persist}, nil
		}
		s.record(history)
		return fi.ActionResult{Flags: fi.RefreshItems, SearchPath: search}, nil
	}
}

func (s *state) undo(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
	s.mu.Lock()
	history := slices.Clone(s.history)
	s.mu.Unlock()
	if len(history) == 0 {
		message(ctx, h, "Nothing to undo.")
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
	var names []string
	for _, d := range history {
		names = append(names, d.name+":"+d.dest)
	}
	what := "action"
	if len(history) > 1 {
		what = "actions"
	}
	if confirm(ctx, h, fmt.Sprintf("Are you sure you want to undo %s %s?", strings.Join(names, ","), what), "&Yes\n&No\n&Cancel", 2) != 1 {
		return fi.ActionResult{Flags: fi.Persist}, nil
	}
	var redo []done
	search := ""
	for _, d := range slices.Backward(history) {
		switch d.name {
		case "copy", "link", "newFile", "newDirectory":
			remove := os.RemoveAll
			if strings.HasPrefix(d.name, "new") {
				// Not a directory where files were made since.
				remove = os.Remove
			}
			if err := remove(d.dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fi.ActionResult{}, err
			}
			search = filepath.Dir(d.dest)
		case "move", "rename":
			if exists(d.src) && !sameEntry(d.dest, d.src) {
				// Another file has its place: it can be undone later.
				message(ctx, h, d.src+" already exists.")
				redo = append(redo, d)
				continue
			}
			if err := move(d.dest, d.src); err != nil {
				return fi.ActionResult{}, err
			}
			_, _ = script.Call(ctx, h, "goda_fi#kind#file#buffer_rename", d.dest, d.src)
			// Undone again, it is moved back.
			redo = append(redo, done{name: d.name, src: d.dest, dest: d.src})
			search = d.src
		}
	}
	s.record(redo)
	return fi.ActionResult{Flags: fi.RefreshItems, SearchPath: search}, nil
}

// safeAction renames, moves or copies src to dest, as ddu-kind-file's: a
// dest there is replaced (src may be dest).
func safeAction(action, src, dest string) error {
	if !isDir(filepath.Dir(dest)) {
		return fmt.Errorf("%s is not a directory", filepath.Dir(dest))
	}
	if action == "copy" {
		return copyPath(src, dest)
	}
	mv := move
	if action == "rename" {
		mv = os.Rename
	}
	if !exists(dest) {
		return mv(src, dest)
	}
	switch {
	case sameEntry(src, dest):
		// Aside first: a rename to another case of the name, or to a hard
		// link of the file, does nothing otherwise.
		temp := aside(src)
		if err := os.Rename(src, temp); err != nil {
			return err
		}
		if exists(dest) {
			if err := os.Remove(dest); err != nil {
				return err
			}
		}
		return os.Rename(temp, dest)
	case under(src, dest):
		return fmt.Errorf("cannot replace %s, which %s is in", dest, src)
	case under(dest, src):
		return fmt.Errorf("cannot move %s into itself", src)
	case isLink(src) && sameFile(src, dest):
		return fmt.Errorf("cannot replace %s, which %s links to", dest, src)
	}
	// dest is removed once src has its place.
	temp := aside(dest)
	if err := os.Rename(dest, temp); err != nil {
		return err
	}
	err := mv(src, dest)
	if err != nil && !exists(dest) {
		return errors.Join(err, os.Rename(temp, dest))
	}
	return errors.Join(err, os.RemoveAll(temp))
}

// aside is a name beside path that no file has.
func aside(path string) string {
	name := path + "___"
	for exists(name) {
		name += "_"
	}
	return name
}

// sameFile reports whether a and b are the same file (links followed).
func sameFile(a, b string) bool { return same(os.Stat, a, b) }

// sameEntry is sameFile, a link not followed: another case of the name where
// it is ignored, or a hard link.
func sameEntry(a, b string) bool { return same(os.Lstat, a, b) }

func same(stat func(string) (fs.FileInfo, error), a, b string) bool {
	ast, err := stat(a)
	if err != nil {
		return false
	}
	bst, err := stat(b)
	return err == nil && os.SameFile(ast, bst)
}

func isLink(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&fs.ModeSymlink != 0
}

// under reports whether path is in the directory dir.
func under(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// move renames src to dest, which is not there, or copies it and removes it
// (another device).
func move(src, dest string) error {
	if err := os.Rename(src, dest); err == nil {
		return nil
	}
	if under(dest, src) {
		return fmt.Errorf("cannot move %s into itself", src)
	}
	if err := copyPath(src, dest); err != nil {
		// Not a part of it.
		return errors.Join(err, os.RemoveAll(dest))
	}
	return os.RemoveAll(src)
}

// copyPath copies a file, a link or a directory (recursively) over dest.
func copyPath(src, dest string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case st.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		_ = os.Remove(dest)
		return os.Symlink(target, dest)
	case st.IsDir():
		if dest == src || strings.HasPrefix(dest, src+string(filepath.Separator)) {
			return fmt.Errorf("cannot copy %s into itself", src)
		}
		if err := os.MkdirAll(dest, st.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyPath(filepath.Join(src, e.Name()), filepath.Join(dest, e.Name())); err != nil {
				return err
			}
		}
		return nil
	case !st.Mode().IsRegular():
		// (Reading a named pipe would wait for ever.)
		return fmt.Errorf("cannot copy %s: not a file", src)
	case sameFile(src, dest):
		// Truncated before it is read.
		return fmt.Errorf("%s and %s are the same file", src, dest)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dest, st.ModTime(), st.ModTime())
}

// executeSystem opens the files with the program of the system, as
// ddu-kind-file's: params.method "nvim-open" (vim.ui.open()), an
// executable ("xdg-open", "open", "wslview", ...), "windows-rundll32",
// "kioclient" or "gio" (which launch desktop files: "kioclient exec" and
// "gio launch"), or "" (the one of the system).
func executeSystem(ctx context.Context, h sdk.Host, a fi.ActionArgs) (fi.ActionResult, error) {
	var p struct {
		Method string `json:"method"`
	}
	if err := fi.Decode(a.ActionParams, &p); err != nil {
		return fi.ActionResult{}, err
	}
	for _, it := range a.Items {
		path := pathOf(it)
		if !filepath.IsAbs(path) {
			path = a.Abs(path)
		}
		var err error
		switch p.Method {
		case "nvim-open":
			_, err = h.Call(ctx, "luaeval", "vim.ui.open(_A)", path)
		case "":
			err = start(systemOpener(runtime.GOOS, path))
		case "windows-rundll32":
			err = start("rundll32", "url.dll,FileProtocolHandler", path)
		case "kioclient":
			err = start("kioclient", "exec", path)
		case "gio":
			err = start("gio", "launch", path)
		default:
			err = start(p.Method, path)
		}
		if err != nil {
			return fi.ActionResult{}, err
		}
	}
	return fi.ActionResult{Flags: fi.None}, nil
}

func systemOpener(goos, path string) (string, string, string) {
	switch goos {
	case "windows":
		return "rundll32", "url.dll,FileProtocolHandler", path
	case "darwin":
		return "open", path, ""
	}
	if _, err := exec.LookPath("wslview"); err == nil && isWSL() {
		return "wslview", path, ""
	}
	return "xdg-open", path, ""
}

func isWSL() bool {
	b, err := os.ReadFile("/proc/version")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}

// start runs a program without waiting for it, apart from Vim.
func start(name string, args ...string) error {
	var list []string
	for _, a := range args {
		if a != "" {
			list = append(list, a)
		}
	}
	return detach.Start(name, list...)
}
