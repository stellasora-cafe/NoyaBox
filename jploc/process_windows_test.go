package jploc

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// The child holds a real process image open until the test closes its stdin.
func TestProcessImageChild(t *testing.T) {
	if os.Getenv("JPLOC_PROCESS_FIXTURE") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
}
func TestProcessImageSelection(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	start := func(dir, name string) {
		t.Helper()
		exe, e := os.Executable()
		must(t, e)
		p := filepath.Join(dir, name)
		in, e := os.Open(exe)
		must(t, e)
		out, e := os.Create(p)
		must(t, e)
		_, e = io.Copy(out, in)
		must(t, e)
		must(t, out.Close())
		must(t, in.Close())
		cmd := exec.Command(p, "-test.run=^TestProcessImageChild$")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Env = append(os.Environ(), "JPLOC_PROCESS_FIXTURE=1")
		pipe, e := cmd.StdinPipe()
		must(t, e)
		must(t, cmd.Start())
		t.Cleanup(func() {
			pipe.Close()
			if e := cmd.Wait(); e != nil {
				t.Error(e)
			}
		})
	}
	start(root, "launcher.exe")
	start(other, "StellaSora.exe")
	must(t, checkStopped(root))
	start(root, "StellaSora.exe")
	if checkStopped(root) == nil {
		t.Fatal("running game in selected directory was not detected")
	}
}
