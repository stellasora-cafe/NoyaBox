//go:build windows

package tracker

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
		// Assign the job before the PyInstaller bootloader can start its child.
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED,
	}
}

type processGuard struct {
	process *os.Process
	mu      sync.Mutex
	job     windows.Handle
}

func attachProcessTree(cmd *exec.Cmd) (*processGuard, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObject: %w", err)
	}
	defer func() {
		if job != 0 {
			windows.CloseHandle(job)
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	var assignErr error
	if err := cmd.Process.WithHandle(func(handle uintptr) {
		assignErr = windows.AssignProcessToJobObject(job, windows.Handle(handle))
	}); err != nil {
		return nil, err
	}
	if assignErr != nil {
		// A host job can restrict nesting even when we own the process and job handles.
		if !errors.Is(assignErr, windows.ERROR_ACCESS_DENIED) &&
			!errors.Is(assignErr, windows.ERROR_NOT_SUPPORTED) &&
			!errors.Is(assignErr, windows.ERROR_CALL_NOT_IMPLEMENTED) {
			return nil, fmt.Errorf("AssignProcessToJobObject: %w", assignErr)
		}
		log.Printf("招募档案引擎无法加入 Windows Job Object，仅能终止主进程: %v", assignErr)
	}
	if err := resumeProcess(uint32(cmd.Process.Pid)); err != nil {
		return nil, fmt.Errorf("恢复招募档案引擎进程: %w", err)
	}
	guard := &processGuard{process: cmd.Process}
	if assignErr == nil {
		guard.job = job
		job = 0
	}
	return guard, nil
}

func resumeProcess(pid uint32) error {
	// os/exec closes the primary thread handle. The suspended process has one thread.
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID == pid {
			thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(thread)
			_, err = windows.ResumeThread(thread)
			return err
		}
	}
	return err
}

func (g *processGuard) Terminate() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job == 0 {
		return killProcess(g.process)
	}
	if err := windows.TerminateJobObject(g.job, 1); err != nil {
		// Closing the last handle also terminates the job.
		if closeErr := windows.CloseHandle(g.job); closeErr != nil {
			return errors.Join(err, closeErr, killProcess(g.process))
		}
		g.job = 0
	}
	return nil
}

func (g *processGuard) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job != 0 {
		if err := windows.CloseHandle(g.job); err != nil {
			log.Printf("关闭招募档案引擎 Windows Job Object: %v", err)
		}
		g.job = 0
	}
}

func killProcess(process *os.Process) error {
	err := process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	// TerminateProcess can reject a process that has exited before Wait reaps it.
	var exited bool
	handleErr := process.WithHandle(func(handle uintptr) {
		state, waitErr := windows.WaitForSingleObject(windows.Handle(handle), 0)
		exited = waitErr == nil && state == windows.WAIT_OBJECT_0
	})
	if exited || errors.Is(handleErr, os.ErrProcessDone) {
		return nil
	}
	return err
}
