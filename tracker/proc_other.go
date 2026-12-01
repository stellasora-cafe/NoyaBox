//go:build !windows

package tracker

import (
	"errors"
	"os"
	"os/exec"
)

func configureProcess(cmd *exec.Cmd) {}

type processGuard struct {
	process *os.Process
}

func attachProcessTree(cmd *exec.Cmd) (*processGuard, error) {
	return &processGuard{process: cmd.Process}, nil
}

func (g *processGuard) Terminate() error { return killProcess(g.process) }

func (g *processGuard) Close() {}

func killProcess(process *os.Process) error {
	err := process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
