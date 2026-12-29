package tracker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func encodeTest(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	storageOK(t, err)
	return data
}

func TestNativeBaseline(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "")
	const base = "testdata/baseline/"
	root := t.TempDir()
	storageOK(t, os.CopyFS(root, os.DirFS(base+"input")))
	storageOK(t, os.Mkdir(filepath.Join(root, "export"), 0755))
	var manifest struct {
		CalendarCovers map[string]struct {
			File, ContentBase64 string
			MtimeNs             int64
		}
		Requests []struct {
			Request struct {
				ID, Method string
				Params     json.RawMessage
			}
			AwaitTask bool
		}
	}
	var golden struct {
		Ready Event
		Cases map[string]struct {
			Response                                struct{ Result json.RawMessage }
			TerminalTask, ResultEvent, ChangedEvent Event
		}
	}
	readStatsFixture(t, base+"manifest.json", &manifest)
	readStatsFixture(t, base+"expected/responses.json", &golden)
	for _, cover := range manifest.CalendarCovers {
		path := filepath.Join(root, cover.File)
		data, err := base64.StdEncoding.DecodeString(cover.ContentBase64)
		storageOK(t, err)
		storageOK(t, writeDiskFile(path, data))
		stamp := time.Unix(0, cover.MtimeNs)
		storageOK(t, os.Chtimes(path, stamp, stamp))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	events := make(chan Event, 64)
	c, err := Start(ctx, Options{OutputDir: root, Offline: true}, func(ev Event) { events <- ev })
	storageOK(t, err)
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	receive := func() Event {
		select {
		case ev := <-events:
			return ev
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return Event{}
		}
	}
	assertStatsGolden(t, receive(), encodeTest(t, golden.Ready))
	ids := map[string]string{}
	stamps := regexp.MustCompile(`stellasora_gacha_\d{8}_\d{6}(?:_\d+)?\.`)
	times := regexp.MustCompile(`("(?:startedAt|finishedAt|time)":")\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d"`)
	normalize := func(v any) json.RawMessage {
		data := string(encodeTest(t, v))
		data = strings.ReplaceAll(data, `\\`, "/")
		data = strings.ReplaceAll(data, filepath.ToSlash(root), "<OUTPUT_DIR>")
		data = stamps.ReplaceAllString(data, "stellasora_gacha_<EXPORT_STAMP>.")
		data = times.ReplaceAllString(data, "${1}<RUN_LOCAL_TIME>\"")
		for id, key := range ids {
			data = strings.ReplaceAll(data, id, key)
		}
		return json.RawMessage(data)
	}
	for _, step := range manifest.Requests {
		r := step.Request
		if !t.Run(r.ID, func(t *testing.T) {
			want := golden.Cases[r.ID]
			var got any
			switch r.Method {
			case "app.state":
				state, err := c.AppState(ctx)
				storageOK(t, err)
				got = state
				// The public DTO exposes supported preferences and local operations.
				var expected AppState
				storageOK(t, json.Unmarshal(want.Response.Result, &expected))
				want.Response.Result = encodeTest(t, expected)
			case "home.summary":
				v, err := c.HomeSummary(ctx)
				storageOK(t, err)
				got = v
			case "roster.load":
				v, err := c.RosterLoad(ctx)
				storageOK(t, err)
				got = v
				var expected RosterData
				storageOK(t, json.Unmarshal(want.Response.Result, &expected))
				want.Response.Result = encodeTest(t, expected)
			case "affinity.load":
				v, err := c.AffinityLoad(ctx)
				storageOK(t, err)
				got = v
			case "calendar.get":
				v, err := c.CalendarGet(ctx)
				storageOK(t, err)
				got = v
			case "records.query":
				var p RecordsQueryParams
				storageOK(t, json.Unmarshal(r.Params, &p))
				v, err := c.RecordsQuery(ctx, p)
				storageOK(t, err)
				if p.Mode == RecordsAll {
					got = recordPage[Record]{v.Records, v.Analysis, v.PageInfo}
				} else {
					got = recordPage[Pool]{v.Pools, v.Analysis, v.PageInfo}
				}
			case "app.shutdown":
				v, err := c.AppShutdown(ctx)
				storageOK(t, err)
				got = v
			default:
				var result any
				switch r.Method {
				case "records.export":
					v, err := c.RecordsExport(ctx, filepath.Join(root, "export"))
					storageOK(t, err)
					result = v
					if len(v.Files) != 2 {
						t.Fatal(v)
					}
					for _, path := range v.Files {
						if !bytes.Equal(storageBytes(t, path), storageBytes(t, base+"expected/export/stellasora_gacha"+filepath.Ext(path))) {
							t.Fatalf("export bytes differ: %s", path)
						}
					}
				case "records.share":
					v, err := c.RecordsShare(ctx, "10000001")
					storageOK(t, err)
					result = v
					var a, b map[string]any
					storageOK(t, readDiskJSON(v.Path, &a))
					storageOK(t, readDiskJSON(base+"expected/share/10000001.json", &b))
					if _, err := time.Parse(time.RFC3339, a["updatedAt"].(string)); err != nil {
						t.Fatal(err)
					}
					a["updatedAt"] = b["updatedAt"]
					assertStatsGolden(t, a, encodeTest(t, b))
				case "accounts.switch":
					var params struct{ Key string }
					storageOK(t, json.Unmarshal(r.Params, &params))
					v, err := c.AccountsSwitch(ctx, params.Key)
					storageOK(t, err)
					result = v
				default:
					t.Fatal(r.Method)
				}
				var op Operation
				for {
					ev := receive()
					if ev.Name == "task" {
						var task Task
						storageOK(t, json.Unmarshal(ev.Payload, &task))
						if task.FinishedAt == "" {
							continue
						}
					}
					if ev.Name != "result" {
						t.Fatal(ev.Name)
					}
					var data JobResultEvent
					storageOK(t, json.Unmarshal(ev.Payload, &data))
					op = data.Operation
					ids[op.OperationID] = "<TASK_ID:" + r.ID + ">"
					assertStatsGolden(t, normalize(ev), encodeTest(t, want.ResultEvent))
					assertStatsGolden(t, normalize(result), normalize(data.Result))
					break
				}
				assertStatsGolden(t, normalize(receive()), encodeTest(t, want.TerminalTask))
				assertStatsGolden(t, normalize(receive()), encodeTest(t, want.ChangedEvent))
				got = op
			}
			assertStatsGolden(t, normalize(got), want.Response.Result)
		}) {
			return
		}
	}
	if !bytes.Equal(storageBytes(t, filepath.Join(root, "accounts.json")), storageBytes(t, base+"expected/accounts.json")) {
		t.Fatal("final account index differs")
	}
}

type fixtureGame struct {
	name string
	open func() gameSession
}

func (g fixtureGame) Processes(context.Context) ([]Process, error) {
	return []Process{{PID: 42, Name: g.name}}, nil
}
func (g fixtureGame) Open(_ context.Context, pid int) (gameSession, error) {
	if pid != 42 {
		return nil, errors.New("unexpected PID")
	}
	return g.open(), nil
}

type fixtureSession struct {
	created       uint64
	uid           string
	uidErr        error
	lang          string
	languageCalls int
	history       func(context.Context, serverProfile) (history, error)
	names         func(context.Context, []int) (map[int]string, error)
	affinity      func(context.Context)
	roster        func(context.Context)
}

func (s *fixtureSession) Close() error                  { return nil }
func (s *fixtureSession) CreationTime() (uint64, error) { return s.created, nil }
func (s *fixtureSession) VerifyUID(ctx context.Context, hint string) (identity, error) {
	return identity{CreationTime: s.created, UID: s.uid, Found: s.uid != "", Field: "playerId"}, s.uidErr
}
func (s *fixtureSession) Language(ctx context.Context, lang string) (string, string, error) {
	s.languageCalls++
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 12*time.Second {
		return "", "", errors.New("missing language budget")
	}
	return s.lang, "", nil
}
func (s *fixtureSession) History(ctx context.Context, p serverProfile) (history, error) {
	if s.history != nil {
		return s.history(ctx, p)
	}
	return history{1: {{Gid: 10901, Time: 1767196800, Ids: []int{199}}}}, nil
}
func (s *fixtureSession) ItemNames(ctx context.Context, ids []int) (map[int]string, error) {
	if s.names != nil {
		return s.names(ctx, ids)
	}
	return map[int]string{199: "游戏内旅人"}, nil
}
func (s *fixtureSession) Affinity(ctx context.Context, _ catalogLookup) ([]AffinityEntry, error) {
	if s.affinity != nil {
		s.affinity(ctx)
	}
	return []AffinityEntry{{ID: 109, Name: "测试"}}, ctx.Err()
}
func (s *fixtureSession) Roster(ctx context.Context, _ catalogLookup, _ func(string)) ([]Character, error) {
	if s.roster != nil {
		s.roster(ctx)
	}
	return []Character{{ID: 109, Name: "测试"}}, ctx.Err()
}

func newTestEngine(t *testing.T, root string, g gameReader, client *http.Client, handler EventHandler) *Client {
	t.Helper()
	c, err := startClient(t.Context(), Options{OutputDir: root, Offline: client == nil, DataURL: "off"}, handler, g, client, func() time.Time { return calendarTestNow })
	storageOK(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		storageOK(t, c.Close(ctx))
	})
	return c
}

func TestCaptureVerification(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "")
	for _, tc := range []struct {
		name, uid   string
		stamp       uint64
		uidErr      error
		blocked, ok bool
	}{
		{"adopt and translate", "10000001", 91, nil, false, true},
		{"pid reused", "10000002", 92, nil, false, false},
		{"uid changed", "10000002", 91, nil, true, false},
		{"verification unavailable", "", 91, errors.New("temporary verification failure"), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			before := &fixtureSession{uid: "10000001", created: 91, lang: "jp"}
			after := &fixtureSession{uid: tc.uid, created: tc.stamp, uidErr: tc.uidErr}
			n := 0
			game := fixtureGame{"StellaSora.exe", func() gameSession {
				n++
				if n == 2 {
					return after
				}
				return before
			}}
			c := newTestEngine(t, root, game, nil, nil)
			result, err := c.RecordsCapture(t.Context(), 42)
			if tc.ok {
				storageOK(t, err)
				if len(result.Warnings) != 0 || result.UID != before.uid || result.Pulls != 1 {
					t.Fatal(result)
				}
				state, err := c.AppState(t.Context())
				storageOK(t, err)
				if state.Summary.UID != before.uid || state.Server != "jp" || state.ServerManual {
					t.Fatal(state)
				}
				p, manual := loadServer(root)
				if p.Key != "jp" || manual {
					t.Fatal(p)
				}
				rows, err := c.RecordsQuery(t.Context(), RecordsQueryParams{Mode: RecordsAll})
				storageOK(t, err)
				if len(rows.Records) != 1 || rows.Records[0].Name != "游戏内旅人" {
					t.Fatal(rows)
				}
				return
			}
			if err == nil {
				t.Fatal("capture accepted")
			}
			if regularFile(filepath.Join(root, before.uid+".json")) || regularFile(filepath.Join(root, "10000002.json")) {
				t.Fatal("archive written after failed verification")
			}
			if regularFile(filepath.Join(root, "account_sessions", "42-91.blocked")) != tc.blocked {
				t.Fatal("incorrect session block")
			}
			storageOK(t, c.Close(t.Context()))
			c = newTestEngine(t, root, game, nil, nil)
			if tc.blocked {
				if _, err = c.AffinityRead(t.Context(), 42); err == nil {
					t.Fatal("blocked affinity accepted")
				}
				if _, err = c.RosterRead(t.Context(), 42); err == nil {
					t.Fatal("blocked roster accepted")
				}
				for _, kind := range []string{"affinity", "roster"} {
					if regularFile(gameCachePath(root, before.uid, kind)) {
						t.Fatal("wrote named cache")
					}
				}
			} else {
				_, err = c.RecordsCapture(t.Context(), 42)
				storageOK(t, err)
			}
		})
	}
}

func TestUnverifiedCacheRetriesUID(t *testing.T) {
	root := t.TempDir()
	s := &fixtureSession{created: 12, uidErr: errors.New("temporary")}
	c := newTestEngine(t, root, fixtureGame{"xtlr.exe", func() gameSession { return s }}, nil, nil)
	a, err := c.AffinityRead(t.Context(), 42)
	storageOK(t, err)
	if a.UID != "" || filepath.Base(a.Path) != "unverified_affinity.json" {
		t.Fatal(a)
	}
	s.uid, s.uidErr = "10000001", nil
	a, err = c.AffinityRead(t.Context(), 42)
	storageOK(t, err)
	if a.UID != s.uid || filepath.Base(a.Path) != "10000001_affinity.json" {
		t.Fatal(a)
	}
}

func TestJobConcurrencyAndCalendar(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered := make(chan string, 4)
	gate := make(chan struct{})
	hold := func(ctx context.Context, name string) {
		entered <- name
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	s := &fixtureSession{created: 1, uid: "10000001", history: func(ctx context.Context, p serverProfile) (history, error) {
		hold(ctx, "capture")
		return storageHistory(12), ctx.Err()
	}, affinity: func(ctx context.Context) { hold(ctx, "affinity") }, roster: func(ctx context.Context) { hold(ctx, "roster") }}
	httpClient := &http.Client{Transport: calendarTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("index") == "1" {
			hold(r.Context(), "calendar")
			return calendarTestJSON(`{"code":0,"data":{"rows":[` + calendarTestRow(1, "限时招募", "") + `]}}`), nil
		}
		return calendarTestJSON(`{"code":0,"data":{"rows":[]}}`), nil
	})}
	c := newTestEngine(t, t.TempDir(), fixtureGame{"xtlr.exe", func() gameSession { return s }}, httpClient, nil)
	var capture Operation
	storageOK(t, c.Call(ctx, "records.capture", map[string]int{"pid": 42}, &capture))
	if _, err := c.UIDSave(ctx, "12345"); err == nil {
		t.Fatal("exclusive operation accepted")
	}
	if _, err := c.AppShutdown(ctx); err == nil {
		t.Fatal("busy shutdown accepted")
	}
	var ops []Operation
	for _, method := range []string{"affinity.read", "roster.read"} {
		var op Operation
		storageOK(t, c.Call(ctx, method, map[string]int{"pid": 42}, &op))
		ops = append(ops, op)
	}
	cal, err := c.CalendarRefresh(ctx, true)
	storageOK(t, err)
	if cal.OperationID == "" {
		t.Fatal(cal)
	}
	loading, err := c.CalendarRefresh(ctx, true)
	storageOK(t, err)
	if !loading.Loading {
		t.Fatal(loading)
	}
	seen := map[string]bool{}
	for range 4 {
		select {
		case v := <-entered:
			seen[v] = true
		case <-ctx.Done():
			t.Fatal("not running in parallel", seen)
		}
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if err = c.WaitJob(cancelled, capture.OperationID, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			var v CaptureResult
			if err := c.WaitJob(ctx, capture.OperationID, &v); err != nil || v.UID != s.uid {
				t.Errorf("wait result %+v, %v", v, err)
			}
		})
	}
	close(gate)
	wg.Wait()
	storageOK(t, c.WaitJob(ctx, capture.OperationID, nil))
	for _, op := range ops {
		storageOK(t, c.WaitJob(ctx, op.OperationID, nil))
	}
	storageOK(t, c.WaitJob(ctx, cal.OperationID, nil))
	cached, err := c.CalendarRefresh(ctx, false)
	storageOK(t, err)
	if !cached.Cached {
		t.Fatal(cached)
	}
}

func TestCloseDuringTransactionAndReentrantEvents(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	clients := make(chan *Client, 1)
	callback := make(chan error, 1)
	terminal := make(chan struct{})
	c := newTestEngine(t, t.TempDir(), nativeGameReader{}, nil, func(ev Event) {
		if ev.Name == "ready" {
			cl := <-clients
			_, err := cl.AppState(ctx)
			callback <- err
		}
		if ev.Name == "task" {
			var task Task
			_ = json.Unmarshal(ev.Payload, &task)
			if task.FinishedAt != "" {
				close(terminal)
			}
		}
	})
	clients <- c
	select {
	case err := <-callback:
		storageOK(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	entered, release := make(chan struct{}), make(chan struct{})
	_, err := c.e.jobs.start("commit", true, func(func(string)) (any, error) {
		return nil, c.e.store.transaction(c.e.ctx, func(tx *storageTx) error {
			close(entered)
			<-release
			return tx.renameAccount(tx.state.Active, "完成")
		})
	})
	storageOK(t, err)
	<-entered
	stopCtx, stop := context.WithCancel(ctx)
	stop()
	if err = c.Close(stopCtx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-c.Done():
		t.Fatal("closed during commit")
	default:
	}
	close(release)
	storageOK(t, c.Close(ctx))
	select {
	case <-terminal:
	case <-ctx.Done():
		t.Fatal("terminal event not drained")
	}
	if c.Alive() {
		t.Fatal("alive after close")
	}
	if _, err = c.AppState(ctx); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if err = c.WaitJob(ctx, "absent", nil); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

type heldDecode struct{ entered, release chan struct{} }

func (h heldDecode) UnmarshalJSON([]byte) error {
	close(h.entered)
	<-h.release
	return nil
}

func TestJobRetentionAndRedaction(t *testing.T) {
	root := t.TempDir()
	c := newTestEngine(t, root, nativeGameReader{}, nil, nil)
	makeJob := func(n int) Operation {
		op, err := c.e.jobs.start("日志", false, func(log func(string)) (any, error) {
			if n == 0 {
				for i := range 102 {
					log(fmt.Sprint(i))
				}
				log("https://private.test/path token:secret")
				log(`{"Ids":[12]}`)
			}
			return n, nil
		})
		storageOK(t, err)
		storageOK(t, c.WaitJob(t.Context(), op.OperationID, nil))
		return op
	}
	first := makeJob(0)
	_, tasks := c.e.jobs.state()
	if len(tasks[0].Logs) != 100 {
		t.Fatal(len(tasks[0].Logs))
	}
	raw := string(encodeTest(t, tasks[0]))
	if strings.Contains(raw, "private.test") || strings.Contains(raw, "secret") || !strings.Contains(raw, "错误详情包含归档内容") {
		t.Fatal("log redaction failed")
	}
	f, err := os.OpenFile(filepath.Join(root, "logs", "desktop.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	storageOK(t, err)
	_, err = f.Write(bytes.Repeat([]byte{'\n'}, 1<<20))
	storageOK(t, err)
	storageOK(t, f.Close())
	waiter := heldDecode{make(chan struct{}), make(chan struct{})}
	waited := make(chan error, 1)
	go func() { waited <- c.WaitJob(t.Context(), first.OperationID, &waiter) }()
	<-waiter.entered
	runDone := make(chan struct{})
	running, err := c.e.jobs.start("等待中", false, func(func(string)) (any, error) {
		select {
		case <-runDone:
		case <-c.e.ctx.Done():
		}
		return true, nil
	})
	storageOK(t, err)
	for i := 1; i <= 256; i++ {
		makeJob(i)
	}
	storageOK(t, c.WaitJob(t.Context(), first.OperationID, nil))
	close(waiter.release)
	storageOK(t, <-waited)
	close(runDone)
	storageOK(t, c.WaitJob(t.Context(), running.OperationID, nil))
	if err = c.WaitJob(t.Context(), first.OperationID, nil); err == nil {
		t.Fatal("old completed result retained")
	}
	if !regularFile(filepath.Join(root, "logs", "desktop.previous.jsonl")) {
		t.Fatal("log rotation missing")
	}
	storageOK(t, c.Close(t.Context()))
	c = newTestEngine(t, root, nativeGameReader{}, nil, nil)
	state, err := c.AppState(t.Context())
	storageOK(t, err)
	if len(state.Tasks) != 50 || len(c.e.jobs.history) != 100 {
		t.Fatal(len(state.Tasks), len(c.e.jobs.history))
	}
}
func TestResourceSyncDuringServerChanges(t *testing.T) {
	for _, changes := range []int{1, 3} {
		t.Run(fmt.Sprint(changes), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			root := t.TempDir()
			t.Setenv("STELLASORA_SERVER", "")
			storageOK(t, writeDiskJSON(filepath.Join(root, "server.json"), serverSettings{Server: "jp"}))
			storageOK(t, writeDiskJSON(filepath.Join(root, "10000001.json"), archivePayload{Version: 1, UID: "10000001", Categories: history{1: {{Gid: 10901, Time: 42, Ids: []int{199}}}}}))
			entered := make(chan int, 4)
			release := make(chan struct{})
			session := &fixtureSession{}
			attempts := 0
			session.names = func(ctx context.Context, ids []int) (map[int]string, error) {
				attempts++
				if len(ids) != 1 || ids[0] != 199 {
					return nil, fmt.Errorf("unexpected item IDs %v", ids)
				}
				entered <- attempts
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return map[int]string{199: fmt.Sprint(attempts)}, nil
			}
			c := newTestEngine(t, root, fixtureGame{"StellaSora.exe", func() gameSession { return session }}, nil, nil)
			var op Operation
			storageOK(t, c.Call(ctx, "resources.sync", map[string]bool{"background": true}, &op))
			for i := 0; i < changes; i++ {
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				key := []string{"tw", "jp", "intl"}[i]
				r, err := c.ServerSave(ctx, key, nil)
				storageOK(t, err)
				if !r.Pending {
					t.Fatal("overlapping sync", r)
				}
				release <- struct{}{}
			}
			if changes == 1 {
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				release <- struct{}{}
			}
			var r ResourcesSyncResult
			storageOK(t, c.WaitJob(ctx, op.OperationID, &r))
			_, _, cat := c.e.server()
			if changes == 3 {
				if !r.Deferred || cat.ItemName(199) == "3" {
					t.Fatal(r, cat.ItemName(199))
				}
			} else if r.NamesFromGame != 1 || !r.Offline || cat.ItemName(199) != "2" {
				t.Fatal(r, cat.ItemName(199))
			}
		})
	}
}

func TestClientBlocksLegacyUploadsBeforeAdmission(t *testing.T) {
	root := t.TempDir()
	c := newTestEngine(t, root, nativeGameReader{}, nil, nil)
	ctx := t.Context()
	for _, method := range []string{"Upload.send", "HHMX.documents", "hhmxAnything", "bogus"} {
		if err := c.Call(ctx, method, nil, nil); err == nil {
			t.Fatal(method)
		}
	}
	for _, flag := range uploadPrefs {
		if err := c.Call(ctx, "preferences.save", map[string]bool{flag: true}, nil); err == nil {
			t.Fatal(flag)
		}
	}
	path := filepath.Join(root, "ui_settings.json")
	storageOK(t, writeDiskFile(path, []byte(`{"auto_upload":true,"auto_upload_hhmx_progress":true,"color_mode":"dark"}`)))
	var op Operation
	storageOK(t, c.Call(ctx, "records.capture", map[string]int{"pid": 0}, &op))
	if err := c.WaitJob(ctx, op.OperationID, nil); err == nil {
		t.Fatal("accepted invalid PID")
	}
	var prefs map[string]any
	storageOK(t, readDiskJSON(path, &prefs))
	if prefs["auto_upload"] != false || prefs["auto_upload_hhmx_progress"] != false || prefs["color_mode"] != "dark" {
		t.Fatal(prefs)
	}
	storageOK(t, os.Remove(path))
	storageOK(t, os.Mkdir(path, 0700))
	for _, method := range []string{"records.capture", "records.import", "affinity.read", "roster.read"} {
		op = Operation{}
		if err := c.Call(ctx, method, jobParams{PID: 42, Paths: []string{"archive.json"}}, &op); err == nil || op.OperationID != "" {
			t.Fatalf("admitted %s with unreadable settings: %+v %v", method, op, err)
		}
	}
}

func TestNativeAccountAndArchiveOperations(t *testing.T) {
	root := t.TempDir()
	session := &fixtureSession{uid: "900001", created: 41}
	c := newTestEngine(t, root, fixtureGame{"xtlr.exe", func() gameSession { return session }}, nil, nil)
	ctx := t.Context()
	ps, err := c.ProcessesList(ctx)
	storageOK(t, err)
	if len(ps) != 1 || ps[0].PID != 42 {
		t.Fatal(ps)
	}
	uid, err := c.UIDRead(ctx, 42)
	storageOK(t, err)
	if uid.UID != session.uid {
		t.Fatal(uid)
	}
	uid, err = c.UIDSave(ctx, session.uid)
	storageOK(t, err)
	if uid.UID != session.uid {
		t.Fatal(uid)
	}
	src := filepath.Join(t.TempDir(), "import.json")
	storageOK(t, writeDiskJSON(src, archivePayload{Version: 1, UID: session.uid, Categories: storageHistory(7, 8)}))
	imported, err := c.RecordsImport(ctx, []string{src})
	storageOK(t, err)
	if len(imported.Files) != 1 || imported.Files[0].AddedPulls != 4 {
		t.Fatal(imported)
	}
	backup, err := c.ArchiveBackup(ctx)
	storageOK(t, err)
	if !regularFile(backup.Path) {
		t.Fatal(backup)
	}
	state, err := c.AppState(ctx)
	storageOK(t, err)
	original := state.ActiveAccount
	_, err = c.AccountsCreate(ctx, "", "合并源")
	storageOK(t, err)
	state, err = c.AppState(ctx)
	storageOK(t, err)
	empty := state.ActiveAccount
	_, err = c.AccountsCreate(ctx, "", "合并目标")
	storageOK(t, err)
	state, err = c.AppState(ctx)
	storageOK(t, err)
	target := state.ActiveAccount
	_, err = c.AccountsRename(ctx, target, "新名字")
	storageOK(t, err)
	_, err = c.AccountsMerge(ctx, empty, target)
	storageOK(t, err)
	_, err = c.AccountsRemove(ctx, target)
	storageOK(t, err)
	_, err = c.AccountsSwitch(ctx, original)
	storageOK(t, err)
	col := 1
	columns := &col
	pref, err := c.PreferencesSave(ctx, PreferencesPatch{PoolColumns: &columns})
	storageOK(t, err)
	if pref.PoolColumns == nil || *pref.PoolColumns != 1 {
		t.Fatal(pref)
	}
	columns = nil
	pref, err = c.PreferencesSave(ctx, PreferencesPatch{PoolColumns: &columns})
	storageOK(t, err)
	if pref.PoolColumns != nil {
		t.Fatal(pref)
	}
}

func TestEngineSyncSnapshotSources(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cn/catalog.json":
			fmt.Fprint(w, `{"version":1,"server":"cn","lang":"cn","items":[{"id":199,"kind":"traveler","name":"远程名字","rarity":5}]}`)
		case "/cn/banners.json":
			fmt.Fprint(w, `{"banners":[{"gid":10999,"name":"新卡池","type":"限定","up":"远程名字"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	t.Setenv("STELLASORA_SERVER", "cn")
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", remote.URL)
	c := newTestEngine(t, t.TempDir(), nativeGameReader{}, &http.Client{}, nil)
	result, err := c.ResourcesSync(t.Context(), false)
	storageOK(t, err)
	_, _, cat := c.e.server()
	info, ok := cat.PoolInfo(10999)
	if result.Registered != 1 || cat.ItemName(199) != "远程名字" || !ok || info.UP != "远程名字" {
		t.Fatal(result, info)
	}
	// Replace the transport to observe attempted destinations without contacting any external host.
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	calls := 0
	http.DefaultTransport = calendarTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "self.test" {
			return nil, fmt.Errorf("unexpected external request to %s", r.URL.Host)
		}
		res := calendarTestResponse(http.StatusFound, strings.NewReader(""))
		res.Header.Set("Location", "https://stella.ennead.cc/legacy")
		return res, nil
	})
	for _, source := range []string{"https://STELLA.ennead.cc./data", "https://raw.githubusercontent.com/beichen24a1/StellaSoraTracker/main"} {
		t.Setenv("SS_CAFE_TRACKER_DATA_URL", source)
		if _, err = c.ResourcesSync(t.Context(), false); err == nil {
			t.Fatal(source)
		}
	}
	if calls != 0 {
		t.Fatal("blocked sources reached transport", calls)
	}
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "https://self.test")
	result, err = c.ResourcesSync(t.Context(), false)
	if err == nil && result.Failed == 0 {
		t.Fatal(result)
	}
	if calls != 1 {
		t.Fatal("unexpected request count after redirect", calls)
	}
}
func TestRecordsViewCacheAndCaptureWarning(t *testing.T) {
	session := &fixtureSession{uid: "10000001", created: 77, names: func(context.Context, []int) (map[int]string, error) { return nil, errors.New("配置表暂不可读") }}
	root := t.TempDir()
	c := newTestEngine(t, root, fixtureGame{"xtlr.exe", func() gameSession { return session }}, nil, nil)
	result, err := c.RecordsCapture(t.Context(), 42)
	storageOK(t, err)
	if result.Pulls != 1 || len(result.Warnings) != 1 {
		t.Fatal(result)
	}
	first, err := c.AppState(t.Context())
	storageOK(t, err)
	cached := c.e.view
	_, err = c.HomeSummary(t.Context())
	storageOK(t, err)
	if c.e.view != cached {
		t.Fatal("identical archive and catalog rebuilt the view")
	}
	data := storageBytes(t, first.ArchivePath)
	updated := bytes.ReplaceAll(data, []byte("199"), []byte("198"))
	if bytes.Equal(data, updated) {
		t.Fatal("fixture has no target item")
	}
	info, err := os.Stat(first.ArchivePath)
	storageOK(t, err)
	storageOK(t, os.WriteFile(first.ArchivePath, updated, 0600))
	later := info.ModTime().Add(time.Second)
	storageOK(t, os.Chtimes(first.ArchivePath, later, later))
	page, err := c.RecordsQuery(t.Context(), RecordsQueryParams{Mode: RecordsAll})
	storageOK(t, err)
	if len(page.Records) != 1 || page.Records[0].ItemID != 198 || c.e.view == cached {
		t.Fatal("stale same-size archive", page)
	}
	cached = c.e.view
	storageOK(t, os.WriteFile(first.ArchivePath, append(updated, ' '), 0600))
	storageOK(t, os.Chtimes(first.ArchivePath, later, later))
	_, err = c.AppState(t.Context())
	storageOK(t, err)
	if c.e.view == cached {
		t.Fatal("stale view after size changed with same mtime")
	}
}

func TestCloseInsideEventHandlerDrainsQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := make(chan *Client, 1)
	closed := make(chan error, 1)
	received := make(chan string, 4)
	c := newTestEngine(t, t.TempDir(), nativeGameReader{}, nil, func(ev Event) {
		received <- ev.Name
		if ev.Name == "ready" {
			cl := <-client
			closed <- cl.Close(ctx)
		}
	})
	c.e.events.publish("changed", Changed{})
	client <- c
	select {
	case err := <-closed:
		storageOK(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-c.e.events.drained:
	case <-ctx.Done():
		t.Fatal("event handler failed to drain")
	}
	if <-received != "ready" || <-received != "changed" {
		t.Fatal("events out of order")
	}
}

func TestGameCachesRequireLiveSessionOwner(t *testing.T) {
	const uid = "10000001"
	for _, kind := range []string{"affinity", "roster"} {
		for _, tc := range []struct {
			name, first, last string
			lastStamp         uint64
			block, read       bool
		}{
			{"already switched", "10000002", "10000002", 91, true, false},
			{"switched during read", uid, "10000002", 91, true, true},
			{"unavailable before", "", uid, 91, false, false},
			{"unavailable after", uid, "", 91, false, true},
			{"reused pid", uid, uid, 92, false, true},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				root := t.TempDir()
				read := false
				markRead := func(context.Context) { read = true }
				first := &fixtureSession{created: 91, uid: tc.first, affinity: markRead, roster: markRead}
				last := &fixtureSession{created: tc.lastStamp, uid: tc.last}
				for _, s := range []*fixtureSession{first, last} {
					if s.uid == "" {
						s.uidErr = errors.New("UID unavailable")
					}
				}
				opens := 0
				c := newTestEngine(t, root, fixtureGame{"xtlr.exe", func() gameSession {
					opens++
					if opens == 1 {
						return first
					}
					return last
				}}, nil, nil)
				storageDo(t, c.e.store, func(tx *storageTx) {
					storageOK(t, tx.checkSession(42, identity{UID: uid, CreationTime: 91}))
				})
				path := gameCachePath(root, uid, kind)
				storageOK(t, writeDiskFile(path, []byte("previous cache")))
				_, err := c.e.readGameCache(t.Context(), kind+".read", 42, func(string) {})
				if err == nil || read != tc.read || regularFile(filepath.Join(root, "account_sessions", "42-91.blocked")) != tc.block {
					t.Fatalf("read=%v error=%v", read, err)
				}
				if string(storageBytes(t, path)) != "previous cache" || regularFile(gameCachePath(root, "", kind)) || regularFile(gameCachePath(root, "10000002", kind)) {
					t.Fatal("cache was replaced")
				}
			})
		}
	}
}

func TestUnboundGameCacheHonorsBlock(t *testing.T) {
	root := t.TempDir()
	s := &fixtureSession{created: 91, uidErr: errors.New("temporary")}
	c := newTestEngine(t, root, fixtureGame{"xtlr.exe", func() gameSession { return s }}, nil, nil)
	block := filepath.Join(root, "account_sessions", "42-91.blocked")
	storageOK(t, exclusiveDiskFile(block, nil))
	if _, err := c.AffinityRead(t.Context(), 42); err == nil || !regularFile(block) || regularFile(gameCachePath(root, "", "affinity")) {
		t.Fatal("unverified cache ignored the session block", err)
	}
}

func TestCaptureLanguageStaysWithinExecutableServers(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "")
	for _, tc := range []struct {
		exe, server, lang string
		scans             int
	}{
		{"xtlr.exe", "cn", "jp", 0}, {"StellaSora.exe", "jp", "cn", 1},
	} {
		s := &fixtureSession{created: 91, uid: "10000001", lang: tc.lang}
		c := newTestEngine(t, t.TempDir(), fixtureGame{tc.exe, func() gameSession { return s }}, nil, nil)
		storageOK(t, c.e.setServer(t.Context(), tc.server, false))
		_, err := c.RecordsCapture(t.Context(), 42)
		storageOK(t, err)
		p, _, _ := c.e.server()
		if p.Key != tc.server || s.languageCalls != tc.scans {
			t.Fatal(tc, p.Key, s.languageCalls)
		}
	}
}

func TestStartupCatalogWaitsForCompleteRefresh(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "")
	s := storageOpen(t, t.TempDir())
	p := serverProfiles["jp"]
	storageDo(t, s, func(tx *storageTx) {
		storageOK(t, tx.saveServer(p.Key, true))
		storageOK(t, writeDiskFile(filepath.Join(s.root, catalogFileName(p)), []byte(`{"items":[{"id":199,"kind":"traveler","name":"new"}]}`)))
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		defer cancel()
		if partial, _, err := s.loadServerCatalog(ctx); !errors.Is(err, context.DeadlineExceeded) || partial != nil {
			t.Fatal("startup observed an incomplete resource update", err)
		}
		storageOK(t, writeDiskFile(filepath.Join(s.root, bannersFileName(p)), []byte(`{"banners":[{"gid":10999,"name":"test","up":"new"}]}`)))
	})
	c := newTestEngine(t, s.root, nativeGameReader{}, nil, nil)
	profile, manual, cat := c.e.server()
	banner, ok := cat.PoolInfo(10999)
	if !manual || profile.Key != "jp" || !ok || cat.ItemName(199) != "new" || banner.UP != "new" {
		t.Fatal(profile, manual, banner, cat.ItemName(199))
	}
}
