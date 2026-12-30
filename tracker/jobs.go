package tracker

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"
)

type JobError struct {
	Task  Task
	cause error
}

func (e *JobError) Unwrap() error { return e.cause }

func (e *JobError) Error() string {
	if e.Task.Error != "" {
		return e.Task.Error
	}
	return fmt.Sprintf("引擎任务 %s: %s", e.Task.ID, e.Task.State)
}

var archiveMessage = regexp.MustCompile(`(?i)["'](?:categories|ids|groups)["']\s*:`)
var addressMessage = regexp.MustCompile(`https?://[^\s<>")]+`)
var secretMessage = regexp.MustCompile(`(?i)(authorization|cookie|token|密码)\s*[:=]\s*\S+`)

func safeMessage(s string) string {
	if archiveMessage.MatchString(s) {
		return "操作未完成；错误详情包含归档内容，已隐藏。请核对文件格式与账号归属。"
	}
	s = addressMessage.ReplaceAllString(s, "[服务地址]")
	s = secretMessage.ReplaceAllString(s, "${1}=[已隐藏]")
	runes := []rune(s)
	return string(runes[:min(len(runes), 2000)])
}

type jobEntry struct {
	cause   error
	task    Task
	result  json.RawMessage
	done    chan struct{}
	waiters int
}

type jobManager struct {
	mu            sync.Mutex
	closing, busy bool
	active        sync.WaitGroup // Admitted calls and workers. Admission and closing share mu.
	jobs          map[string]*jobEntry
	completed     []string    // Oldest completion first.
	history       []*jobEntry // Most recently started first.
	events        *eventBus
	logDir        string
}

func newJobManager(root string, events *eventBus) *jobManager {
	j := &jobManager{events: events, jobs: map[string]*jobEntry{}, logDir: filepath.Join(root, "logs")}
	for _, name := range []string{"desktop.previous.jsonl", "desktop.jsonl"} {
		f, err := os.Open(filepath.Join(j.logDir, name))
		if err != nil {
			continue
		}
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 4096), 4<<20)
		for scan.Scan() {
			var t Task
			if json.Unmarshal(scan.Bytes(), &t) != nil || t.ID == "" {
				continue
			}
			switch t.State {
			case TaskCancelled, TaskFailed, TaskSucceeded:
			default:
				continue
			}
			t.Error = safeMessage(t.Error)
			t.Logs = t.Logs[max(0, len(t.Logs)-100):]
			for i := range t.Logs {
				t.Logs[i].Message = safeMessage(t.Logs[i].Message)
			}
			j.remember(&jobEntry{task: t})
		}
		f.Close()
	}
	return j
}

func (j *jobManager) remember(e *jobEntry) {
	j.history = append([]*jobEntry{e}, j.history[:min(len(j.history), 99)]...)
}

func (j *jobManager) state() (bool, []Task) {
	j.mu.Lock()
	defer j.mu.Unlock()
	list := make([]Task, min(50, len(j.history)))
	for i := range list {
		list[i] = j.history[i].task
		list[i].Logs = slices.Clone(list[i].Logs)
	}
	return j.busy, list
}

func (j *jobManager) start(label string, exclusive bool, work func(func(string)) (any, error)) (Operation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closing {
		return Operation{}, io.EOF
	}
	if exclusive && j.busy {
		return Operation{}, errors.New("正在完成当前操作，请稍候再试")
	}
	if exclusive {
		j.busy = true
	}
	e := &jobEntry{
		task: Task{ID: rand.Text(), Label: label, Exclusive: exclusive, State: TaskRunning,
			StartedAt: taskTime(), Logs: []TaskLog{}},
		done: make(chan struct{}),
	}
	j.jobs[e.task.ID] = e
	j.remember(e)
	j.active.Add(1)
	go func() {
		defer j.active.Done()
		progress := func(s string) {
			j.mu.Lock()
			defer j.mu.Unlock()
			j.log(e, s)
		}
		progress("开始" + label)
		result, err := work(progress)
		var data json.RawMessage
		if err == nil && result != nil {
			data, err = json.Marshal(result)
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if err != nil {
			e.cause = evidence.Capture(err)
			e.task.State = TaskFailed
			if errors.Is(err, context.Canceled) {
				e.task.State = TaskCancelled
			}
			e.task.Error = safeMessage(err.Error())
			j.log(e, e.task.Error)
		} else {
			e.task.State = TaskSucceeded
			j.log(e, label+"完成")
			e.result = data
			if data != nil {
				j.events.publish("result", JobResultEvent{Operation{e.task.ID}, data})
			}
		}
		e.task.FinishedAt = taskTime()
		if exclusive {
			j.busy = false
		}
		j.persist(e.task)
		j.completed = append(j.completed, e.task.ID)
		j.trim()
		j.events.publish("task", e.task)
		j.events.publish("changed", Changed{j.busy})
		close(e.done)
	}()
	return Operation{e.task.ID}, nil
}

func taskTime() string { return time.Now().Format("2006-01-02T15:04:05") }

func (j *jobManager) log(e *jobEntry, msg string) {
	e.task.Logs = append(e.task.Logs, TaskLog{taskTime(), safeMessage(msg)})
	if len(e.task.Logs) > 100 {
		e.task.Logs = e.task.Logs[1:]
	}
	j.events.publish("task", e.task)
}

func (j *jobManager) persist(t Task) {
	// Logs and error text can contain profile filenames. Only keep a typed outcome.
	t.Logs = nil
	t.Error = ""
	if os.MkdirAll(j.logDir, 0700) != nil {
		return
	}
	path := filepath.Join(j.logDir, "desktop.jsonl")
	if info, err := os.Stat(path); err == nil && info.Size() > 1<<20 {
		if os.Rename(path, filepath.Join(j.logDir, "desktop.previous.jsonl")) != nil {
			return
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err == nil {
		defer f.Close()
		_ = json.NewEncoder(f).Encode(t)
	}
}

func (j *jobManager) trim() {
	if len(j.completed) <= 256 {
		return
	}
	cut := len(j.completed) - 256
	recent := j.completed[cut:]
	kept := slices.DeleteFunc(j.completed[:cut], func(id string) bool {
		if j.jobs[id].waiters > 0 {
			return false
		}
		delete(j.jobs, id)
		return true
	})
	j.completed = append(kept, recent...)
}

func (j *jobManager) wait(ctx context.Context, id string, out any) error {
	j.mu.Lock()
	if j.closing {
		j.mu.Unlock()
		return io.EOF
	}
	e := j.jobs[id]
	if e == nil {
		j.mu.Unlock()
		return errors.New("引擎任务不存在")
	}
	e.waiters++
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		e.waiters--
		j.trim()
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.done:
	}
	if e.task.State != TaskSucceeded {
		t := e.task
		t.Logs = slices.Clone(t.Logs)
		return &JobError{Task: t, cause: e.cause}
	}
	if out != nil {
		if e.result == nil {
			return errors.New("引擎任务没有返回结果")
		}
		return json.Unmarshal(e.result, out)
	}
	return nil
}
