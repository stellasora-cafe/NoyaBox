package tracker

import (
	"bufio"
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	requestLimit       = 1 << 20
	responseLimit      = 16 << 20
	stderrLimit        = 4 << 10
	jobLimit           = 256
	readyTimeout       = 15 * time.Second
	closeTimeout       = 3 * time.Second
	closeRetryInterval = 250 * time.Millisecond
	closeExitGrace     = 2 * time.Second
)

type Event struct {
	Type    string          `json:"type"`
	Name    string          `json:"name"`
	Payload json.RawMessage `json:"payload"`
}

// EventHandler receives events in stdout order. It may call client methods.
type EventHandler func(Event)

type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return e.Message }

type JobError struct {
	Task Task
}

func (e *JobError) Error() string {
	if e.Task.Error != "" {
		return e.Task.Error
	}
	return fmt.Sprintf("引擎任务 %s: %s", e.Task.ID, e.Task.State)
}

type request struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type message struct {
	Event
	ID     *uint64         `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *RPCError       `json:"error"`
}

type writeRequest struct {
	ctx  context.Context
	line []byte
}

type job struct {
	id      string
	task    Task
	result  json.RawMessage
	updated chan struct{}
	waiters int
}

type Client struct {
	cmd       *exec.Cmd
	guard     *processGuard
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	sendTurn  chan struct{}
	writes    chan writeRequest
	done      chan struct{} // The transport has stopped.
	reaped    chan struct{} // The process and stderr reader have finished.
	ready     chan struct{}
	idle      chan struct{}
	stderr    stderrTail
	closeOnce sync.Once
	closeErr  error
	killOnce  sync.Once
	killErr   error

	mu          sync.Mutex
	terminalErr error
	nextID      uint64
	pending     map[uint64]chan message
	jobs        map[string]*list.Element
	recentJobs  list.List
	eventWake   chan struct{}
	events      []Event
}

// Start waits for the protocol handshake. The context controls startup only.
func Start(ctx context.Context, spec LaunchSpec, handler EventHandler) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cmd := exec.Command(spec.Executable, spec.Args...)
	cmd.Dir, cmd.Env = spec.WorkDir, spec.Env
	cmd.WaitDelay = time.Second
	configureProcess(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	client := &Client{
		cmd:      cmd,
		stdin:    stdin,
		stdout:   stdout,
		sendTurn: make(chan struct{}, 1),
		writes:   make(chan writeRequest),
		done:     make(chan struct{}),
		reaped:   make(chan struct{}),
		ready:    make(chan struct{}, 1),
		idle:     make(chan struct{}, 1),
		pending:  make(map[uint64]chan message),
		jobs:     make(map[string]*list.Element),
	}
	cmd.Stderr = &client.stderr
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, fmt.Errorf("启动招募档案引擎: %w", err)
	}
	client.guard, err = attachProcessTree(cmd)
	if err != nil {
		killErr := killProcess(cmd.Process)
		stdout.Close()
		if killErr == nil {
			cmd.Wait()
		} else {
			stdin.Close()
		}
		return nil, fmt.Errorf("设置招募档案引擎进程清理: %w", errors.Join(err, killErr))
	}
	if handler != nil {
		client.eventWake = make(chan struct{}, 1)
		go client.dispatchEvents(handler)
	}
	go client.writeLoop()
	go client.readLoop(stdout)

	select {
	case <-client.ready:
		return client, nil
	case <-client.done:
		err = client.transportError()
		// Give an exiting engine a chance to flush its startup diagnostics.
		select {
		case <-client.reaped:
		case <-time.After(100 * time.Millisecond):
			client.kill()
		case <-ctx.Done():
			client.kill()
		}
	case <-ctx.Done():
		err = ctx.Err()
		client.kill()
	}
	<-client.reaped
	if tail := strings.TrimSpace(client.StderrTail()); tail != "" {
		return nil, fmt.Errorf("等待招募档案引擎就绪: %w\n%s", err, tail)
	}
	return nil, fmt.Errorf("等待招募档案引擎就绪: %w", err)
}

// Call sends a JSON object and decodes the reply into out, if supplied.
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	methodName := strings.ToLower(method)
	if strings.HasPrefix(methodName, "upload.") || strings.HasPrefix(methodName, "hhmx") {
		return errors.New("招募档案引擎已禁用第三方数据传输")
	}
	payload, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("编码 %s 参数: %w", method, err)
	}
	if bytes.Equal(payload, []byte("null")) {
		payload = []byte("{}")
	}
	if payload[0] != '{' {
		return errors.New("引擎请求参数必须是 JSON 对象")
	}
	if method == "preferences.save" {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(payload, &fields); err != nil {
			return err
		}
		for field := range fields {
			switch field {
			case "color_mode", "auto_update", "update_channel", "pool_columns":
			default:
				return errors.New("不支持的设置项")
			}
		}
	}
	switch method {
	case "records.capture", "records.import", "affinity.read", "roster.read":
		if err := c.disableLegacyUploads(ctx); err != nil {
			return fmt.Errorf("关闭旧版档案的第三方数据传输: %w", err)
		}
	}
	return c.call(ctx, method, payload, out)
}

func (c *Client) disableLegacyUploads(ctx context.Context) error {
	type uploadPreferences struct {
		Rem          bool `json:"auto_upload"`
		HHMX         bool `json:"auto_upload_hhmx"`
		HHMXProgress bool `json:"auto_upload_hhmx_progress"`
	}
	var state struct {
		Preferences uploadPreferences `json:"preferences"`
	}
	if err := c.Call(ctx, "app.state", nil, &state); err != nil {
		return err
	}
	disabled := uploadPreferences{}
	if state.Preferences == disabled {
		return nil
	}
	// The engine persists these flags before starting the job. Public saves
	// cannot change them, including while the job is running.
	payload, err := json.Marshal(disabled)
	if err != nil {
		return err
	}
	if err := c.call(ctx, "preferences.save", payload, &state.Preferences); err != nil {
		return err
	}
	if state.Preferences != disabled {
		return errors.New("引擎未关闭旧版设置")
	}
	return nil
}

func (c *Client) call(ctx context.Context, method string, payload json.RawMessage, out any) error {
	reply := make(chan message, 1)
	id, err := c.send(ctx, method, payload, reply)
	if err != nil {
		return err
	}
	defer c.forgetRequest(id)

	var response message
	select {
	case response = <-reply:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		// The reader may have delivered a final reply immediately before EOF.
		select {
		case response = <-reply:
		default:
			return c.transportError()
		}
	}
	if response.Error != nil {
		return response.Error
	}
	return decodeResult(response.Result, out)
}

func (c *Client) send(ctx context.Context, method string, payload json.RawMessage, reply chan message) (uint64, error) {
	// Reserve the next ID in wire order, while letting queued callers cancel.
	select {
	case c.sendTurn <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-c.done:
		return 0, c.transportError()
	}
	defer func() { <-c.sendTurn }()
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	line, err := json.Marshal(request{ID: id, Method: method, Params: payload})
	if err != nil {
		return 0, err
	}
	if len(line)+1 > requestLimit {
		return 0, fmt.Errorf("引擎请求超过 %d 字节", requestLimit)
	}
	line = append(line, '\n')
	c.mu.Lock()
	c.pending[id] = reply
	c.mu.Unlock()
	select {
	case c.writes <- writeRequest{ctx: ctx, line: line}:
		return id, nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-c.done:
		err = c.transportError()
	}
	c.forgetRequest(id)
	return 0, err
}

func (c *Client) forgetRequest(id uint64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func decodeResult(result json.RawMessage, out any) error {
	if out != nil {
		if err := json.Unmarshal(result, out); err != nil {
			return fmt.Errorf("解码引擎结果: %w", err)
		}
	}
	return nil
}

func (c *Client) writeLoop() {
	for {
		select {
		case <-c.done:
			return
		case request := <-c.writes:
			if request.ctx.Err() != nil {
				continue
			}
			if _, err := c.stdin.Write(request.line); err != nil {
				c.stopTransport(fmt.Errorf("写入引擎请求: %w", err))
				return
			}
		}
	}
}

func (c *Client) readLoop(stdout io.ReadCloser) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), responseLimit)
	var err error
	for scanner.Scan() {
		if err = c.readMessage(scanner.Bytes()); err != nil {
			break
		}
	}
	if err == nil {
		err = scanner.Err()
	}
	if err != nil {
		c.stopTransport(fmt.Errorf("读取引擎消息: %w", err))
		c.kill()
	} else {
		c.stopTransport(io.EOF)
	}
	stdout.Close()
	c.cmd.Wait()
	c.guard.Close()
	close(c.reaped)
}

func (c *Client) readMessage(line []byte) error {
	if !utf8.Valid(line) {
		return errors.New("引擎消息不是有效的 UTF-8")
	}
	var incoming message
	if err := json.Unmarshal(line, &incoming); err != nil {
		return err
	}
	if incoming.Type == "event" {
		return c.readEvent(incoming.Event)
	}
	if incoming.ID == nil {
		if incoming.Error != nil {
			return incoming.Error
		}
		return errors.New("引擎响应缺少请求编号")
	}
	if incoming.Error == nil && incoming.Result == nil {
		return errors.New("引擎响应缺少结果")
	}
	c.mu.Lock()
	if reply, ok := c.pending[*incoming.ID]; ok {
		delete(c.pending, *incoming.ID)
		reply <- incoming
	}
	c.mu.Unlock()
	return nil
}

func (c *Client) readEvent(event Event) error {
	if strings.HasPrefix(strings.ToLower(event.Name), "hhmx") {
		return nil
	}
	switch event.Name {
	case "ready":
		var ready Ready
		if err := json.Unmarshal(event.Payload, &ready); err != nil {
			return err
		}
		if ready.ProtocolVersion != 1 {
			return fmt.Errorf("不支持的引擎协议版本 %d", ready.ProtocolVersion)
		}
		select {
		case c.ready <- struct{}{}:
		default:
		}
	case "changed":
		var changed Changed
		if json.Unmarshal(event.Payload, &changed) == nil && !changed.Busy {
			select {
			case c.idle <- struct{}{}:
			default:
			}
		}
	case "task":
		var task Task
		if err := json.Unmarshal(event.Payload, &task); err != nil {
			return err
		}
		if task.ID != "" {
			c.mu.Lock()
			item := c.jobLocked(task.ID)
			item.task = task
			item.notify()
			c.trimJobsLocked()
			c.mu.Unlock()
		}
	case "result":
		var result JobResultEvent
		if err := json.Unmarshal(event.Payload, &result); err != nil {
			return err
		}
		if result.OperationID != "" {
			c.mu.Lock()
			item := c.jobLocked(result.OperationID)
			item.result = result.Result
			item.notify()
			c.trimJobsLocked()
			c.mu.Unlock()
		}
	}
	if c.eventWake != nil {
		c.mu.Lock()
		if c.terminalErr == nil {
			c.events = append(c.events, event)
		}
		c.mu.Unlock()
		select {
		case c.eventWake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (c *Client) dispatchEvents(handler EventHandler) {
	for {
		c.mu.Lock()
		events := c.events
		c.events = nil
		c.mu.Unlock()
		for _, event := range events {
			handler(event)
		}
		select {
		case <-c.eventWake:
		case <-c.done:
			c.mu.Lock()
			remaining := c.events
			c.events = nil
			c.mu.Unlock()
			for _, event := range remaining {
				handler(event)
			}
			return
		}
	}
}

func (c *Client) jobLocked(id string) *job {
	if entry, ok := c.jobs[id]; ok {
		c.recentJobs.MoveToFront(entry)
		return entry.Value.(*job)
	}
	item := &job{id: id, updated: make(chan struct{})}
	c.jobs[id] = c.recentJobs.PushFront(item)
	return item
}

func (c *Client) trimJobsLocked() {
	for entry := c.recentJobs.Back(); c.recentJobs.Len() > jobLimit && entry != nil; {
		previous := entry.Prev()
		item := entry.Value.(*job)
		if item.waiters == 0 {
			delete(c.jobs, item.id)
			c.recentJobs.Remove(entry)
		}
		entry = previous
	}
}

func (j *job) notify() {
	close(j.updated)
	j.updated = make(chan struct{})
}

// WaitJob waits for a terminal task event and, if out is supplied, its result.
// Use nil for operations that only report task completion.
func (c *Client) WaitJob(ctx context.Context, operationID string, out any) error {
	if operationID == "" {
		return errors.New("引擎未返回任务编号")
	}
	c.mu.Lock()
	item := c.jobLocked(operationID)
	item.waiters++
	c.trimJobsLocked()
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		item.waiters--
		c.trimJobsLocked()
		c.mu.Unlock()
	}()

	for {
		c.mu.Lock()
		task, result, updated, terminal := item.task, item.result, item.updated, c.terminalErr
		c.mu.Unlock()
		switch task.State {
		case TaskFailed, TaskCancelled:
			task.Logs = slices.Clone(task.Logs)
			return &JobError{Task: task}
		case TaskSucceeded:
			if out == nil || result != nil {
				return decodeResult(result, out)
			}
		}
		if terminal != nil {
			return terminal
		}
		select {
		case <-updated:
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
		}
	}
}

func (c *Client) RunJob(ctx context.Context, method string, params, out any) error {
	var operation Operation
	if err := c.Call(ctx, method, params, &operation); err != nil {
		return err
	}
	return c.WaitJob(ctx, operation.OperationID, out)
}

func (c *Client) stopTransport(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.terminalErr == nil {
		c.terminalErr = err
		close(c.done)
	}
}

func (c *Client) transportError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminalErr
}

func (c *Client) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Close retries RPC shutdown until accepted or the context expires, then reaps the engine.
func (c *Client) Close(ctx context.Context) error {
	c.closeOnce.Do(func() {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, closeTimeout)
			defer cancel()
		}
		c.requestShutdown(ctx)
		select {
		case <-c.reaped:
			return
		default:
		}

		// Closing stdin can block behind a write until the process exits.
		stdinClosed := make(chan struct{})
		go func() {
			c.stdin.Close()
			close(stdinClosed)
		}()
		timer := time.NewTimer(closeExitGrace)
		defer timer.Stop()
		select {
		case <-c.reaped:
		case <-timer.C:
			if c.closeErr = c.kill(); c.closeErr != nil {
				return
			}
			<-c.reaped
		}
		<-stdinClosed
	})
	return c.closeErr
}

func (c *Client) requestShutdown(ctx context.Context) {
	retry := time.NewTicker(closeRetryInterval)
	defer retry.Stop()
	for c.Alive() && ctx.Err() == nil {
		if _, err := c.AppShutdown(ctx); err == nil {
			return
		}
		select {
		case <-c.idle:
		case <-retry.C:
		case <-c.done:
			// The transport has ended. Wait for the process or the grace deadline.
		case <-ctx.Done():
			return
		}
	}
	select {
	case <-c.reaped:
	case <-ctx.Done():
	}
}

func (c *Client) kill() error {
	c.killOnce.Do(func() {
		c.killErr = c.guard.Terminate()
		c.stdout.Close()
	})
	return c.killErr
}

func (c *Client) StderrTail() string {
	c.stderr.mu.Lock()
	defer c.stderr.mu.Unlock()
	return strings.ToValidUTF8(string(c.stderr.data), "")
}

type stderrTail struct {
	mu   sync.Mutex
	data []byte
}

func (s *stderrTail) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(p) >= stderrLimit {
		s.data = append(s.data[:0], p[len(p)-stderrLimit:]...)
	} else {
		if excess := len(s.data) + len(p) - stderrLimit; excess > 0 {
			copy(s.data, s.data[excess:])
			s.data = s.data[:len(s.data)-excess]
		}
		s.data = append(s.data, p...)
	}
	return len(p), nil
}
