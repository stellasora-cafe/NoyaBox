package tracker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func helperSpec(t *testing.T, scenario string) LaunchSpec {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return LaunchSpec{
		Executable: executable,
		Args:       []string{"-test.run=^TestTrackerHelperProcess$", "--", scenario},
		Env:        append(os.Environ(), "GO_WANT_TRACKER_HELPER_PROCESS=1"),
	}
}

func startHelper(t *testing.T, scenario string, handler EventHandler) (*Client, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	client, err := Start(ctx, helperSpec(t, scenario), handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return client, ctx
}

func TestClientHandshakeAndRPC(t *testing.T) {
	events := make(chan Event, 8)
	client, ctx := startHelper(t, "normal", func(event Event) { events <- event })
	if !client.Alive() {
		t.Fatal("engine is not alive after readiness")
	}
	select {
	case event := <-events:
		var ready Ready
		if err := json.Unmarshal(event.Payload, &ready); err != nil ||
			event.Type != "event" || event.Name != "ready" || ready.ProtocolVersion != 1 {
			t.Fatalf("unexpected handshake: %+v (%v)", event, err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	state, err := client.AppState(ctx)
	if err != nil || state.ProtocolVersion != 1 || state.Preferences.ColorMode != "dark" {
		t.Fatalf("app state: %+v (%v)", state, err)
	}
	roster, err := client.RosterLoad(ctx)
	if err != nil || len(roster.Characters) != 1 || roster.Characters[0].Name != largeCharacterName() {
		t.Fatalf("large roster: %d characters (%v)", len(roster.Characters), err)
	}
	_, err = client.AffinityLoad(ctx)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != "ValueError" || rpcErr.Message != "好感度缓存不可用" {
		t.Fatalf("unexpected RPC error: %v", err)
	}
	if err := client.Call(ctx, "test.echo", []int{1}, nil); err == nil {
		t.Error("accepted non-object params")
	}
	if err := client.Call(ctx, "test.echo", map[string]string{"value": strings.Repeat("x", requestLimit)}, nil); err == nil {
		t.Error("accepted oversized request")
	}
	capture, err := client.RecordsCapture(ctx, 123)
	if err != nil || capture.UID != "12345" || capture.Pulls != 123 {
		t.Fatalf("records capture: %+v (%v)", capture, err)
	}
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if client.Alive() {
		t.Fatal("engine is still alive after Close")
	}
	if tail := client.StderrTail(); len(tail) > stderrLimit ||
		!strings.HasSuffix(tail, "已收到关闭请求") || strings.Contains(tail, "起始诊断") {
		t.Fatalf("unexpected stderr tail of %d bytes", len(tail))
	}
	if _, err := client.AppState(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("call after Close: %v", err)
	}
	if err := client.Close(ctx); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestClientJobEventOrdering(t *testing.T) {
	client, ctx := startHelper(t, "normal", nil)
	for _, timing := range []string{"after-response", "before-response", "result-first"} {
		t.Run(timing, func(t *testing.T) {
			var result PathResult
			err := client.RunJob(ctx, "test.job", map[string]string{"timing": timing}, &result)
			if err != nil || result.Path != timing+".json" {
				t.Fatalf("RunJob: %+v (%v)", result, err)
			}
			var cached PathResult
			err = client.WaitJob(ctx, timing, &cached)
			if err != nil || cached != result {
				t.Fatalf("cached job: %+v (%v)", cached, err)
			}
		})
	}
	for _, state := range []TaskState{TaskFailed, TaskCancelled} {
		err := client.RunJob(ctx, "test.jobFailure", map[string]TaskState{"state": state}, nil)
		var jobErr *JobError
		if !errors.As(err, &jobErr) || jobErr.Task.State != state || jobErr.Error() != "任务测试错误" {
			t.Fatalf("%s job: %v", state, err)
		}
	}
	refresh, err := client.CalendarRefresh(ctx, true)
	if err != nil || refresh.OperationID == "" {
		t.Fatalf("calendar refresh: %+v (%v)", refresh, err)
	}
	if err := client.WaitJob(ctx, refresh.OperationID, nil); err != nil {
		t.Fatalf("job without a result payload: %v", err)
	}
}

func TestClientConcurrentCallsAndCancellation(t *testing.T) {
	received := make(chan struct{}, 1)
	client, ctx := startHelper(t, "normal", func(event Event) {
		if event.Name == "received" {
			received <- struct{}{}
		}
	})
	callCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	result := make(chan error, 1)
	go func() {
		result <- client.Call(callCtx, "test.hold", nil, nil)
	}()
	select {
	case <-received:
		cancel()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call: %v", err)
	}

	var calls sync.WaitGroup
	for i := range 32 {
		calls.Go(func() {
			var value int
			err := client.Call(ctx, "test.echo", map[string]int{"value": i}, &value)
			if err != nil || value != i {
				t.Errorf("echo %d: %d (%v)", i, value, err)
			}
		})
	}
	calls.Wait()
}

func TestClientRecordsQuery(t *testing.T) {
	client, ctx := startHelper(t, "normal", nil)
	pools, err := client.RecordsQuery(ctx, RecordsQueryParams{})
	if err != nil || len(pools.Pools) != 1 || pools.Total != 1 || pools.Pools[0].Entries[0].ItemID != 8 {
		t.Fatalf("five query: %+v (%v)", pools, err)
	}
	rows, err := client.RecordsQuery(ctx, RecordsQueryParams{Mode: RecordsAll})
	if err != nil || len(rows.Records) != 1 || !rows.Records[0].Five || rows.Records[0].ItemID != 8 {
		t.Fatalf("all query: %+v (%v)", rows, err)
	}
}

func TestClientBlocksThirdPartyRPC(t *testing.T) {
	client, ctx := startHelper(t, "normal", nil)
	for _, method := range []string{"upload.send", "upload.sendHhmx", "UPLOAD.future", "hhmx.documents", "hhmxSync"} {
		var rpcErr *RPCError
		if err := client.Call(ctx, method, nil, nil); err == nil || errors.As(err, &rpcErr) || !strings.Contains(err.Error(), "禁用第三方数据传输") {
			t.Fatalf("method %q was not blocked locally: %v", method, err)
		}
	}
	for _, field := range []string{"auto_upload", "auto_upload_hhmx", "auto_upload_hhmx_progress"} {
		var rpcErr *RPCError
		if err := client.Call(ctx, "preferences.save", map[string]bool{field: true}, nil); err == nil || errors.As(err, &rpcErr) {
			t.Fatalf("setting %q was not blocked locally: %v", field, err)
		}
	}
}

func TestClientDisablesLegacyUploadsBeforeJobs(t *testing.T) {
	for _, method := range []string{"records.capture", "records.import", "affinity.read", "roster.read"} {
		t.Run(method, func(t *testing.T) {
			client, ctx := startHelper(t, "legacy-upload", nil)
			if err := client.Call(ctx, method, nil, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClientBlocksJobWhenLegacySettingsCannotBeSaved(t *testing.T) {
	client, ctx := startHelper(t, "reject-upload-preferences", nil)
	_, err := client.RecordsImport(ctx, []string{"test.json"})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != "SaveFailed" {
		t.Fatalf("expected a settings error before import: %v", err)
	}
}

func TestClientStartupFailureAndTimeout(t *testing.T) {
	t.Run("startup failure", func(t *testing.T) {
		_, err := Start(context.Background(), helperSpec(t, "startup-failure"), nil)
		if !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "缺少引擎依赖") {
			t.Fatalf("startup error: %v", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		_, err := Start(ctx, helperSpec(t, "no-ready"), nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("startup deadline: %v", err)
		}
	})
}

func TestClientCloseKillsStuckEngine(t *testing.T) {
	client, _ := startHelper(t, "no-shutdown", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if client.Alive() {
		t.Fatal("stuck engine is still alive")
	}
}

func TestClientCloseWaitsForBusyEngine(t *testing.T) {
	rejected := make(chan struct{}, 1)
	client, ctx := startHelper(t, "busy-shutdown", func(event Event) {
		if event.Name == "shutdown-rejected" {
			select {
			case rejected <- struct{}{}:
			default:
			}
		}
	})
	closed := make(chan error, 1)
	go func() { closed <- client.Close(ctx) }()
	select {
	case <-rejected:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := client.Call(ctx, "test.finishWrite", nil, nil); err != nil {
		t.Fatalf("completing the write during shutdown: %v", err)
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !client.cmd.ProcessState.Success() || !strings.HasSuffix(client.StderrTail(), "已收到关闭请求") {
		t.Fatalf("engine did not shut down cleanly after the write: %v", client.cmd.ProcessState)
	}
}

func TestClientCloseKillsBusyEngineOnDeadline(t *testing.T) {
	childPIDs := make(chan int, 1)
	client, startup := startHelper(t, "stuck-busy-shutdown", func(event Event) {
		if event.Name == "test.child" {
			var pid int
			if err := json.Unmarshal(event.Payload, &pid); err != nil {
				t.Error(err)
				return
			}
			childPIDs <- pid
		}
	})
	var child *os.Process
	if runtime.GOOS == "windows" {
		select {
		case pid := <-childPIDs:
			var err error
			child, err = os.FindProcess(pid)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				child.Kill()
				child.Release()
			})
		case <-startup.Done():
			t.Fatal(startup.Err())
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.DeadlineExceeded || client.Alive() || client.cmd.ProcessState.Success() ||
		!strings.Contains(client.StderrTail(), "shutdown rejected while busy") {
		t.Fatalf("expected forced termination after a busy rejection and deadline, got %v (%v)", client.cmd.ProcessState, ctx.Err())
	}
	if child != nil {
		exited := make(chan error, 1)
		go func() {
			_, err := child.Wait()
			exited <- err
		}()
		select {
		case err := <-exited:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("engine child survived forced shutdown")
		}
	}
}

func TestResolveEnginePriority(t *testing.T) {
	root := t.TempDir()
	opts := ResolveOptions{
		EnginePath: filepath.Join(root, "specified.exe"),
		SourceDir:  filepath.Join(root, "source"),
		ExeDir:     filepath.Join(root, "bin"),
		Cwd:        filepath.Join(root, "work"),
		DataDir:    filepath.Join(root, "data"),
		OutputDir:  filepath.Join(root, "output"),
		AppRoot:    filepath.Join(root, "app"),
		AssetsDir:  filepath.Join(root, "assets"),
		Offline:    true,
	}
	envEngine := filepath.Join(root, "environment.exe")
	t.Setenv("SS_CAFE_TRACKER_ENGINE", envEngine)
	t.Setenv("SS_CAFE_TRACKER_SOURCE", "")
	paths := []string{
		opts.EnginePath,
		envEngine,
		filepath.Join(opts.ExeDir, "engine", engineFilename),
		filepath.Join(opts.ExeDir, "engine", "StellaSoraEngine", engineFilename),
		filepath.Join(opts.ExeDir, engineFilename),
		filepath.Join(opts.DataDir, "engine", engineFilename),
		filepath.Join(opts.DataDir, "engine", "StellaSoraEngine", engineFilename),
		filepath.Join(opts.DataDir, engineFilename),
		filepath.Join(opts.Cwd, "build", "engine", engineFilename),
		filepath.Join(opts.Cwd, "build", "engine", "StellaSoraEngine", engineFilename),
		filepath.Join(opts.Cwd, "build", engineFilename),
	}
	for _, path := range paths {
		writeFixture(t, path)
	}
	writeFixture(t, filepath.Join(opts.SourceDir, "stellasora_toolkit", "desktop_engine.py"))
	if err := os.MkdirAll(opts.AssetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	python := filepath.Join(opts.Cwd, ".venv-tracker", "Scripts", "python.exe")
	writeFixture(t, python)
	args := []string{"--output", opts.OutputDir, "--app-root", opts.AppRoot, "--assets", opts.AssetsDir, "--offline"}
	for _, want := range paths {
		spec, err := ResolveEngine(opts)
		if err != nil || spec.Source != "sidecar" || spec.Executable != want ||
			spec.WorkDir != filepath.Dir(want) || spec.AssetsDir != opts.AssetsDir || !slices.Equal(spec.Args, args) {
			t.Fatalf("want %s, got %+v (%v)", want, spec, err)
		}
		if err := os.Remove(want); err != nil {
			t.Fatal(err)
		}
	}
	spec, err := ResolveEngine(opts)
	devArgs := append([]string{"-m", "stellasora_toolkit.desktop_engine"}, args...)
	if err != nil || spec.Source != "python-dev" || spec.Executable != python || spec.WorkDir != opts.SourceDir ||
		spec.AssetsDir != opts.AssetsDir || !slices.Contains(spec.Env, "PYTHONPATH="+opts.SourceDir) || !slices.Equal(spec.Args, devArgs) {
		t.Fatalf("Python dev fallback: %s, %s, %v (%v)", spec.Executable, spec.WorkDir, spec.Args, err)
	}
	wrapper := filepath.Join(opts.SourceDir, "engine_entry.py")
	writeFixture(t, wrapper)
	spec, err = ResolveEngine(opts)
	if err != nil || !slices.Equal(spec.Args, append([]string{wrapper}, args...)) {
		t.Fatalf("Python wrapper: %v (%v)", spec.Args, err)
	}
}

func TestResolveEngineParentAndMissing(t *testing.T) {
	root := t.TempDir()
	opts := ResolveOptions{ExeDir: filepath.Join(root, "bin"), Cwd: filepath.Join(root, "a", "b", "c")}
	t.Setenv("SS_CAFE_TRACKER_ENGINE", "")
	t.Setenv("SS_CAFE_TRACKER_SOURCE", "")
	t.Setenv("SS_CAFE_TRACKER_ASSETS", "")
	if _, err := ResolveEngine(opts); err == nil || !strings.Contains(err.Error(), "找不到招募档案引擎") {
		t.Fatalf("expected a Chinese resolution error, got %v", err)
	}
	source := filepath.Join(root, "third_party", "stellasora-tracker")
	writeFixture(t, filepath.Join(source, "stellasora_toolkit", "desktop_engine.py"))
	assetsDir := filepath.Join(source, "assets")
	writeFixture(t, filepath.Join(assetsDir, "travelers", "103.png"))
	writeFixture(t, filepath.Join(root, ".venv-tracker", "Scripts", "python.exe"))
	spec, err := ResolveEngine(opts)
	if err != nil || spec.WorkDir != source || spec.Source != "python-dev" || spec.AssetsDir != assetsDir ||
		!slices.Equal(spec.Args[len(spec.Args)-2:], []string{"--assets", assetsDir}) {
		t.Fatalf("parent search: %+v (%v)", spec, err)
	}
}

func TestResolveEngineEnvironmentSourceAndPathPython(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "upstream")
	pythonName := "python"
	if runtime.GOOS == "windows" {
		pythonName += ".exe"
		t.Setenv("PATHEXT", ".EXE")
	}
	pythonDir := filepath.Join(root, "path")
	python := filepath.Join(pythonDir, pythonName)
	writeFixture(t, python)
	if err := os.Chmod(python, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(source, "stellasora_toolkit", "desktop_engine.py"))
	t.Setenv("PATH", pythonDir)
	t.Setenv("SS_CAFE_TRACKER_ENGINE", "")
	t.Setenv("SS_CAFE_TRACKER_SOURCE", source)
	spec, err := ResolveEngine(ResolveOptions{ExeDir: root, Cwd: root})
	if err != nil || spec.Executable != python || spec.WorkDir != source {
		t.Fatalf("environment fallback: %s, %s (%v)", spec.Executable, spec.WorkDir, err)
	}
}

func TestResolveAssetPath(t *testing.T) {
	outputDir := t.TempDir()
	cover := strings.Repeat("a", 64) + ".webp"
	writeFixture(t, filepath.Join(outputDir, "calendar", "images", cover))
	for _, test := range []struct {
		url  string
		path string
	}{
		{"app://calendar/" + cover + "?v=123", "calendar/images/" + cover},
		{"app://calendar/example.webp?v=123", "assets/calendar/example.webp"},
		{"app://assets/travelers/12.png", "assets/travelers/12.png"},
		{"app://travelers/./%E6%98%9F.png?v=1#cover", "assets/travelers/星.png"},
		{"app://assets/../outside", ""},
		{"app://calendar/%2e%2E%2foutside", ""},
		{"app://%2e%2e/outside", ""},
		{"app://assets/%5c..%5coutside", ""},
		{"app://assets/C:/outside", ""},
		{"app://assets/..%20/outside", ""},
		{"app://assets//outside", ""},
		{"app://assets/%00.png", ""},
		{"app://assets/", ""},
		{"https://example.test/image.png", ""},
	} {
		t.Run(test.url, func(t *testing.T) {
			got, ok := ResolveAssetPath(outputDir, test.url)
			if test.path == "" {
				if ok || got != "" {
					t.Fatalf("accepted invalid path %q", got)
				}
				return
			}
			if want := filepath.Join(outputDir, filepath.FromSlash(test.path)); !ok || got != want {
				t.Fatalf("got %q (%v), want %q", got, ok, want)
			}
		})
	}
}

func TestResolveAssetsDirPriority(t *testing.T) {
	root := t.TempDir()
	opts := ResolveOptions{
		ExeDir:     filepath.Join(root, "bin"),
		Cwd:        filepath.Join(root, "work"),
		DataDir:    filepath.Join(root, "data"),
		AssetsDir:  "override",
		EnginePath: filepath.Join(root, engineFilename),
	}
	t.Setenv("SS_CAFE_TRACKER_ASSETS", "environment-assets")
	t.Setenv("SS_CAFE_TRACKER_SOURCE", "")
	writeFixture(t, opts.EnginePath)
	paths := []string{
		filepath.Join(opts.Cwd, opts.AssetsDir),
		filepath.Join(opts.Cwd, "environment-assets"),
		filepath.Join(opts.ExeDir, "engine", "assets"),
		filepath.Join(opts.ExeDir, "assets"),
		filepath.Join(opts.DataDir, "engine", "assets"),
		filepath.Join(opts.Cwd, "build", "engine", "assets"),
		filepath.Join(opts.Cwd, "third_party", "stellasora-tracker", "assets"),
	}
	for _, path := range paths {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range append(paths, "") {
		if got := ResolveAssetsDir(opts); got != want {
			t.Fatalf("ResolveAssetsDir() = %q, want %q", got, want)
		}
		args := []string{"--output", opts.DataDir, "--app-root", opts.ExeDir}
		if want != "" {
			args = append(args, "--assets", want)
		}
		spec, err := ResolveEngine(opts)
		if err != nil || spec.AssetsDir != want || !slices.Equal(spec.Args, args) {
			t.Fatalf("want args %v, got %+v (%v)", args, spec, err)
		}
		if want != "" {
			if err := os.Remove(want); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestResolvePortraitPath(t *testing.T) {
	outputDir := t.TempDir()
	assetsDir := t.TempDir()
	bundledTraveler := filepath.Join(assetsDir, "travelers", "103.png")
	cachedTraveler := filepath.Join(outputDir, "assets", "travelers", "103.png")
	disc := filepath.Join(assetsDir, "discs", "214001.png")
	emblem := filepath.Join(assetsDir, "emblems", "103.png")
	for _, path := range []string{bundledTraveler, cachedTraveler, disc, emblem} {
		writeFixture(t, path)
	}
	for _, test := range []struct {
		kind string
		id   int
		want string
	}{
		{"traveler", 103, cachedTraveler},
		{"traveller", 103, cachedTraveler},
		{"character", 103, cachedTraveler},
		{"旅人", 103, cachedTraveler},
		{"unknown", 103, cachedTraveler},
		{" Disc ", 214001, disc},
		{"秘纹", 214001, disc},
		{"唱片", 214001, disc},
		{"emblem", 103, emblem},
		{"calendar", 103, ""},
		{"traveler", 999, ""},
		{"traveler", 0, ""},
		{"disc", -1, ""},
	} {
		if got, ok := ResolvePortraitPath(outputDir, assetsDir, test.kind, test.id); got != test.want || ok != (test.want != "") {
			t.Errorf("%s/%d: got %q (%v), want %q", test.kind, test.id, got, ok, test.want)
		}
	}
	if got, ok := ResolveCharacterPortraitPath(outputDir, "", 103); !ok || got != cachedTraveler {
		t.Fatalf("cache-only traveler: got %q (%v), want %q", got, ok, cachedTraveler)
	}
	if err := os.Remove(cachedTraveler); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cachedTraveler, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := ResolveCharacterPortraitPath(outputDir, assetsDir, 103); !ok || got != bundledTraveler {
		t.Fatalf("bundled traveler: got %q (%v), want %q", got, ok, bundledTraveler)
	}
}

func writeFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func largeCharacterName() string { return strings.Repeat("星", 50_000) }

func TestTrackerHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_TRACKER_HELPER_PROCESS") != "1" {
		return
	}
	scenario := os.Args[len(os.Args)-1]
	switch scenario {
	case "startup-failure":
		fmt.Fprintln(os.Stderr, "缺少引擎依赖")
		os.Exit(1)
	case "no-ready":
		time.Sleep(time.Minute)
		os.Exit(1)
	}

	encoder := json.NewEncoder(os.Stdout)
	send := func(value any) {
		if err := encoder.Encode(value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	event := func(name string, payload any) {
		send(map[string]any{"type": "event", "name": name, "payload": payload})
	}
	event("ready", Ready{ProtocolVersion: 1})
	busy := scenario == "busy-shutdown" || scenario == "stuck-busy-shutdown"
	if busy {
		event("changed", Changed{Busy: true})
	}
	if scenario == "stuck-busy-shutdown" && runtime.GOOS == "windows" {
		spec := helperSpec(t, "no-ready")
		child := exec.Command(spec.Executable, spec.Args...)
		child.Env, child.Stdout, child.Stderr = spec.Env, os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		event("test.child", child.Process.Pid)
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64<<10), requestLimit)
	legacyEnabled := scenario == "legacy-upload" || scenario == "reject-upload-preferences"
	preferences := map[string]any{
		"color_mode": "dark", "future_field": []int{1},
		"auto_upload": legacyEnabled, "auto_upload_hhmx": legacyEnabled, "auto_upload_hhmx_progress": legacyEnabled,
	}
	var previousID, heldID uint64
	for scanner.Scan() {
		var req request
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil || req.ID <= previousID {
			fmt.Fprintf(os.Stderr, "invalid request: %v, id %d after %d\n", err, req.ID, previousID)
			os.Exit(2)
		}
		previousID = req.ID
		reply := func(result any) { send(map[string]any{"id": req.ID, "result": result}) }
		replyError := func(code, message string) {
			send(map[string]any{"id": req.ID, "error": RPCError{Code: code, Message: message}})
		}
		switch req.Method {
		case "records.capture", "records.import", "affinity.read", "roster.read":
			if preferences["auto_upload"] == true || preferences["auto_upload_hhmx"] == true || preferences["auto_upload_hhmx_progress"] == true {
				replyError("UnsafeJob", "job received with legacy preferences enabled")
				continue
			}
		}
		switch req.Method {
		case "app.state":
			reply(map[string]any{"protocolVersion": 1, "preferences": preferences})
		case "preferences.save":
			if scenario == "reject-upload-preferences" {
				replyError("SaveFailed", "could not write preferences")
				continue
			}
			if err := json.Unmarshal(req.Params, &preferences); err != nil {
				replyError("InvalidPreferences", err.Error())
				continue
			}
			reply(preferences)
		case "records.import", "affinity.read", "roster.read":
			reply(Operation{OperationID: req.Method})
		case "roster.load":
			reply(RosterData{Characters: []Character{{Name: largeCharacterName()}}})
		case "affinity.load":
			send(map[string]any{"id": req.ID, "error": RPCError{Code: "ValueError", Message: "好感度缓存不可用"}})
		case "records.capture":
			var params struct{ PID int }
			_ = json.Unmarshal(req.Params, &params)
			event("task", Task{ID: "capture", State: TaskSucceeded})
			event("result", JobResultEvent{
				Operation: Operation{OperationID: "capture"},
				Result:    fmt.Appendf(nil, `{"uid":"12345","pulls":%d}`, params.PID),
			})
			reply(Operation{OperationID: "capture"})
		case "records.query":
			var params RecordsQueryParams
			_ = json.Unmarshal(req.Params, &params)
			if params.Mode == RecordsAll {
				reply(recordPage[Record]{Items: []Record{{RecentFive: RecentFive{ItemID: 8}, Five: true}}, PageInfo: PageInfo{Total: 1}})
			} else {
				reply(recordPage[Pool]{Items: []Pool{{Entries: []PoolEntry{{ItemID: 8}}}}, PageInfo: PageInfo{Total: 1}})
			}
		case "test.hold":
			heldID = req.ID
			event("received", struct{}{})
		case "test.echo":
			if heldID != 0 {
				send(map[string]any{"id": heldID, "result": nil})
				heldID = 0
			}
			var params struct {
				Value int
			}
			if err := json.Unmarshal(req.Params, &params); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			reply(params.Value)
		case "test.job":
			var params struct {
				Timing string
			}
			_ = json.Unmarshal(req.Params, &params)
			op := Operation{OperationID: params.Timing}
			if params.Timing == "after-response" {
				reply(op)
			}
			task := func() { event("task", Task{ID: op.OperationID, State: TaskSucceeded}) }
			result := func() {
				event("result", map[string]any{"operationId": op.OperationID, "result": PathResult{Path: params.Timing + ".json"}})
			}
			if params.Timing == "result-first" {
				result()
				task()
			} else {
				task()
				result()
			}
			if params.Timing != "after-response" {
				reply(op)
			}
		case "test.jobFailure":
			var params struct {
				State TaskState
			}
			_ = json.Unmarshal(req.Params, &params)
			event("task", Task{ID: string(params.State), State: params.State, Error: "任务测试错误"})
			reply(Operation{OperationID: string(params.State)})
		case "calendar.refresh":
			event("task", Task{ID: "calendar", State: TaskSucceeded})
			reply(CalendarRefreshResult{Operation: Operation{OperationID: "calendar"}})
		case "test.finishWrite":
			busy = false
			event("changed", Changed{Busy: false})
			reply(OKResult{OK: true})
		case "app.shutdown":
			if busy {
				fmt.Fprintln(os.Stderr, "shutdown rejected while busy")
				send(map[string]any{"id": req.ID, "error": RPCError{Code: "ValueError", Message: "正在保存数据，请稍后关闭"}})
				event("shutdown-rejected", nil)
				continue
			}
			if scenario == "no-shutdown" {
				time.Sleep(time.Minute)
			}
			reply(OKResult{OK: true})
			if scenario == "busy-shutdown" {
				// A packaged engine can take time to clean up after acknowledging shutdown.
				time.Sleep(400 * time.Millisecond)
			}
			fmt.Fprint(os.Stderr, "起始诊断", strings.Repeat("x", stderrLimit*2), "已收到关闭请求")
			os.Exit(0)
		default:
			send(map[string]any{"id": req.ID, "error": RPCError{Code: "UnknownMethod", Message: req.Method}})
		}
	}
	if scenario == "stuck-busy-shutdown" {
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}
