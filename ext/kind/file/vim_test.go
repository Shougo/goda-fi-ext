package file

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestVimBuffers runs testdata/buffer.vim, on file.vim, in Vim ($GODA_VIM, or
// "vim" in $PATH) and Neovim ($GODA_NVIM, "nvim").
func TestVimBuffers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the names of the buffers are written another way")
	}
	for _, ed := range []struct {
		env, name, feature string
		args               []string
	}{
		{"GODA_VIM", "vim", "+eval", []string{"-N", "-u", "NONE", "-i", "NONE", "-es"}},
		{"GODA_NVIM", "nvim", "NVIM", []string{"--headless", "--clean"}},
	} {
		t.Run(ed.name, func(t *testing.T) {
			bin := os.Getenv(ed.env)
			if bin == "" {
				bin = ed.name
			}
			if out, err := exec.Command(bin, "--version").Output(); err != nil || !strings.Contains(string(out), ed.feature) {
				t.Skipf("no %s", ed.name)
			}
			rtp, dir := t.TempDir(), t.TempDir()
			dir, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			script, err := os.ReadFile("file.vim")
			if err != nil {
				t.Fatal(err)
			}
			autoload := filepath.Join(rtp, "autoload", "goda_fi", "kind")
			if err := os.MkdirAll(autoload, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(autoload, "file.vim"), script, 0o644); err != nil {
				t.Fatal(err)
			}
			result := filepath.Join(rtp, "result")
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, append(ed.args, "-S", filepath.Join("testdata", "buffer.vim"))...)
			cmd.Env = append(os.Environ(), "GODA_RTP="+rtp, "GODA_RESULT="+result, "GODA_DIR="+filepath.ToSlash(dir))
			out, err := cmd.CombinedOutput()
			got, readErr := os.ReadFile(result)
			if readErr != nil {
				t.Fatalf("no result: %v %v\n%s", err, readErr, out)
			}
			if s := strings.TrimSpace(string(got)); s != "ok" {
				t.Error(s)
			}
		})
	}
}
