package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// OutputDir is the final tracker data directory. Offline disables network refreshes.
type Options struct {
	OutputDir      string
	Offline        bool
	DataURL        string
	DataHTTPClient *http.Client
}

type Client struct{ e *engine }

// Start loads the local archive. Once started, the engine owns its job contexts.
func Start(ctx context.Context, opts Options, handler EventHandler) (*Client, error) {
	return startClient(ctx, opts, handler, nativeGameReader{}, nil, nil)
}

func startClient(ctx context.Context, opts Options, handler EventHandler, reader gameReader, httpClient *http.Client, now func() time.Time) (*Client, error) {
	s, err := openStore(ctx, opts.OutputDir)
	if err != nil {
		return nil, err
	}
	catalog, manual, err := s.loadServerCatalog(ctx)
	if err != nil {
		return nil, err
	}
	events := newEventBus(handler)
	e := &engine{store: s, reader: reader, events: events, profile: catalog.profile, manual: manual, catalog: catalog, offline: opts.Offline, dataURL: opts.DataURL, dataClient: opts.DataHTTPClient, done: make(chan struct{})}
	e.ctx, e.cancel = context.WithCancel(context.Background())
	e.jobs = newJobManager(s.root, events)
	e.calendar = newOfficialCalendar(s.root, opts.Offline, httpClient, now, events.enqueue, e.jobs.start)
	if err = ctx.Err(); err != nil {
		e.stop(false)
		return nil, err
	}
	events.publish("ready", Ready{1})
	return &Client{e}, nil
}

func (s *store) loadServerCatalog(ctx context.Context) (*catalogView, bool, error) {
	var manual bool
	catalog, err := transactionResult(ctx, s, func(tx *storageTx) (*catalogView, error) {
		var profile serverProfile
		profile, manual = loadServer(tx.root)
		return loadCatalog(tx.root, profile)
	})
	return catalog, manual, err
}

// Done closes after admitted work has stopped and disk transactions have finished.
func (c *Client) Done() <-chan struct{} { return c.e.done }
func (c *Client) Alive() bool {
	j := c.e.jobs
	j.mu.Lock()
	defer j.mu.Unlock()
	return !j.closing
}
func (c *Client) Close(ctx context.Context) error {
	c.e.stop(false)
	select {
	case <-c.Done():
		return nil
	default:
	}
	select {
	case <-c.Done():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) WaitJob(ctx context.Context, id string, out any) error {
	return c.e.jobs.wait(ctx, id, out)
}

func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	e := c.e
	j := e.jobs
	j.mu.Lock()
	if j.closing {
		j.mu.Unlock()
		return io.EOF
	}
	j.active.Add(1)
	j.mu.Unlock()
	defer j.active.Done()
	if err := ctx.Err(); err != nil {
		return err
	}
	name := strings.ToLower(method)
	if strings.HasPrefix(name, "upload.") || strings.HasPrefix(name, "hhmx") {
		return errors.New("招募档案引擎已禁用第三方数据传输")
	}
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if bytes.Equal(data, []byte("null")) {
		data = []byte("{}")
	}
	if data[0] != '{' {
		return errors.New("引擎请求参数必须是 JSON 对象")
	}
	callCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(e.ctx, cancel)
	defer func() { stop(); cancel() }()
	value, err := e.call(callCtx, method, data)
	if err != nil || out == nil {
		return err
	}
	data, err = json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (c *Client) RunJob(ctx context.Context, method string, params, out any) error {
	var op Operation
	if err := c.Call(ctx, method, params, &op); err != nil {
		return err
	}
	return c.WaitJob(ctx, op.OperationID, out)
}
