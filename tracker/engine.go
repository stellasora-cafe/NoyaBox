package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type viewKey struct {
	revision archiveRevision
	server   string
	catalog  uint64
}

type engine struct {
	store        *store
	reader       gameReader
	calendar     *officialCalendar
	jobs         *jobManager
	events       *eventBus
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	offline      bool
	dataURL      string
	dataClient   *http.Client
	resourceGate sync.Mutex
	mu           sync.Mutex // Inside a storage transaction when both locks are needed.
	profile      serverProfile
	manual       bool
	catalog      *catalogView
	key          viewKey
	view         *recordsView
}

func (e *engine) stop(rejectBusy bool) error {
	j := e.jobs
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closing {
		if rejectBusy {
			return io.EOF
		}
		return nil
	}
	if rejectBusy && j.busy {
		return errors.New("正在保存数据，请稍后关闭")
	}
	j.closing = true
	e.cancel()
	go func() {
		e.calendar.stop()
		j.active.Wait()
		e.events.stop()
		// The handler may itself be waiting in Close. It drains independently.
		close(e.done)
	}()
	return nil
}

func (e *engine) invalidate() {
	e.mu.Lock()
	e.view = nil
	e.mu.Unlock()
}

func transactionResult[T any](ctx context.Context, s *store, fn func(*storageTx) (T, error)) (T, error) {
	var result T
	err := s.transaction(ctx, func(tx *storageTx) error {
		var err error
		result, err = fn(tx)
		return err
	})
	return result, err
}

func (e *engine) call(ctx context.Context, method string, data json.RawMessage) (any, error) {
	switch method {
	case "app.shutdown":
		return OKResult{true}, e.stop(true)
	case "app.lifecycle":
		state := Lifecycle{}
		e.jobs.mu.Lock()
		state.Busy = e.jobs.busy
		e.jobs.mu.Unlock()
		state.Update.Status = "idle"
		return state, nil
	case "processes.list":
		return e.reader.Processes(ctx)
	case "calendar.get":
		return e.calendar.snapshot(), nil
	case "calendar.refresh":
		var p struct{ Force bool }
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, err
		}
		return e.calendar.refresh(p.Force)
	case "app.state", "records.query", "home.summary":
		return e.readView(ctx, method, data)
	case "affinity.load":
		return transactionResult(ctx, e.store, func(tx *storageTx) (AffinityData, error) {
			_, _, cat := e.server()
			return tx.loadAffinity(cat)
		})
	case "roster.load":
		return transactionResult(ctx, e.store, func(tx *storageTx) (RosterData, error) {
			_, _, cat := e.server()
			return tx.loadRoster(cat)
		})
	case "preferences.save":
		var patch PreferencesPatch
		if err := json.Unmarshal(data, &patch); err != nil {
			return nil, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		for key := range fields {
			switch key {
			case "color_mode", "auto_update", "update_channel", "pool_columns":
			default:
				return nil, errors.New("不支持的设置项")
			}
		}
		if _, ok := fields["pool_columns"]; ok && patch.PoolColumns == nil {
			var automatic *int
			patch.PoolColumns = &automatic
		}
		value, err := transactionResult(ctx, e.store, func(tx *storageTx) (Preferences, error) { return tx.savePreferences(patch) })
		if err == nil {
			e.changed()
		}
		return value, err
	}
	label, ok := jobLabels[method]
	if !ok {
		return nil, errors.New("不支持的请求")
	}
	var p jobParams
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	switch method {
	case "accounts.switch", "accounts.rename", "accounts.remove", "accounts.merge":
		if p.Key == "" {
			return nil, errors.New("账号不存在")
		}
	case "records.export":
		if info, err := os.Stat(p.Directory); err != nil || !info.IsDir() {
			return nil, errors.New("导出目录无效")
		}
	case "records.import":
		if len(p.Paths) == 0 || len(p.Paths) > 100 {
			return nil, errors.New("请选择 JSON / CSV 文件")
		}
		for _, path := range p.Paths {
			ext := strings.ToLower(filepath.Ext(path))
			if ext != ".json" && ext != ".csv" {
				return nil, errors.New("请选择 JSON / CSV 文件")
			}
		}
	}
	switch method {
	case "records.capture", "records.import", "affinity.read", "roster.read":
		if err := e.store.transaction(ctx, (*storageTx).disableUploadPreferences); err != nil {
			return nil, err
		}
	}
	exclusive := method != "affinity.read" && method != "roster.read" && !(method == "resources.sync" && p.Background)
	jobCtx := evidence.Carry(e.ctx, ctx)
	return e.jobs.start(label, exclusive, func(progress func(string)) (any, error) {
		defer evidence.Guard(jobCtx)
		phase := map[string]string{"records.capture": "capture", "records.import": "import", "records.export": "export", "records.share": "export"}[method]
		if phase == "" {
			phase = "database"
		}
		evidence.Phase(jobCtx, "tracker", phase)
		evidence.Note(jobCtx, evidence.Step{Detail: method})
		result, err := e.runJob(jobCtx, method, p, progress)
		return result, evidence.Capture(err)
	})
}

func (e *engine) changed() {
	e.jobs.mu.Lock()
	defer e.jobs.mu.Unlock()
	e.events.publish("changed", Changed{e.jobs.busy})
}

func (e *engine) readView(ctx context.Context, method string, data json.RawMessage) (any, error) {
	return transactionResult(ctx, e.store, func(tx *storageTx) (any, error) {
		e.mu.Lock()
		profile, manual, cat := e.profile, e.manual, e.catalog
		view, key := e.view, e.key
		e.mu.Unlock()
		if view == nil || key.server != profile.Key || key.catalog != cat.Version() {
			key.revision = archiveRevision{}
		}
		snap, err := tx.readSnapshot(&key.revision)
		if err != nil {
			return nil, err
		}
		if snap.revision.path == "" || key.revision != snap.revision {
			view = buildRecordsView(viewInput{snap.UID, snap.Groups}, cat)
			e.mu.Lock()
			if e.catalog == cat {
				e.view = view
				e.key = viewKey{snap.revision, profile.Key, cat.Version()}
			}
			e.mu.Unlock()
		}
		switch method {
		case "home.summary":
			account, err := tx.account("")
			if err != nil {
				return nil, err
			}
			roster := cachedGameSummary(tx.root, account.UID, "roster", cat)
			affinity := cachedGameSummary(tx.root, account.UID, "affinity", cat)
			return buildHomeSummary(account.Key, account.UID, view, roster, affinity), nil
		case "records.query":
			var p RecordsQueryParams
			if err := json.Unmarshal(data, &p); err != nil {
				return nil, err
			}
			page, err := view.query(p)
			if err != nil {
				return nil, err
			}
			if p.Mode == RecordsAll {
				// The legacy endpoint exposes ItemKind only for five-stars.
				// Use the catalog for four-star portraits on the native analysis page.
				if p.Analyze {
					for i, row := range page.Records {
						if item, ok := cat.items[row.ItemID]; ok && item.Rarity == 4 {
							page.Records[i].Kind = item.Kind
						}
					}
				}
				return recordPage[Record]{page.Records, page.Analysis, page.PageInfo}, nil
			}
			return recordPage[Pool]{page.Pools, page.Analysis, page.PageInfo}, nil
		}
		busy, tasks := e.jobs.state()
		servers := make([]Server, 0, len(serverOrder))
		for _, k := range serverOrder {
			servers = append(servers, Server{k, serverProfiles[k].Label})
		}
		account, err := tx.account("")
		if err != nil {
			return nil, err
		}
		return AppState{
			ProtocolVersion: 1, Version: "2.0.1", Busy: busy, Offline: e.offline,
			Preferences: tx.preferences(), Accounts: tx.listAccountsWithRevision(snap.revision), ActiveAccount: snap.AccountKey,
			Server: profile.Key, ServerManual: manual, Servers: servers,
			ArchivePath: tx.archivePath(account), Summary: view.Summary, Tasks: tasks, OutputPath: tx.root,
			Update: json.RawMessage(`{"status":"idle","automatic":false}`),
		}, nil
	})
}

type jobParams struct {
	PID        int      `json:"pid,omitempty"`
	UID        string   `json:"uid,omitempty"`
	Name       string   `json:"name,omitempty"`
	Key        string   `json:"key,omitempty"`
	Target     string   `json:"target,omitempty"`
	Directory  string   `json:"directory,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Manual     *bool    `json:"manual,omitempty"`
	Background bool     `json:"background,omitempty"`
}

var jobLabels = map[string]string{
	"records.capture": "抓取抽卡记录",
	"records.import":  "导入记录",
	"records.export":  "导出记录",
	"records.share":   "导出分享文件",
	"affinity.read":   "读取好感度",
	"roster.read":     "读取角色数据",
	"uid.read":        "读取游戏 UID",
	"uid.save":        "保存 UID",
	"server.save":     "同步资源",
	"resources.sync":  "同步资源",
	"archive.backup":  "创建备份",
	"accounts.create": "账号操作",
	"accounts.switch": "账号操作",
	"accounts.remove": "账号操作",
	"accounts.rename": "账号操作",
	"accounts.merge":  "账号操作",
}

func (e *engine) runJob(ctx context.Context, method string, p jobParams, progress func(string)) (any, error) {
	switch method {
	case "records.capture":
		return e.capture(ctx, p.PID, progress)
	case "affinity.read", "roster.read":
		return e.readGameCache(ctx, method, p.PID, progress)
	case "uid.read":
		return e.readUID(ctx, p.PID)
	case "server.save":
		if err := e.setServer(ctx, p.Key, p.Manual == nil || *p.Manual); err != nil {
			return nil, err
		}
		return e.syncResources(ctx, 0, progress)
	case "resources.sync":
		return e.syncResources(ctx, 0, progress)
	}
	return transactionResult(ctx, e.store, func(tx *storageTx) (any, error) {
		var err error
		switch method {
		case "records.export":
			out, err := tx.exportRecords(p.Directory)
			if err == nil {
				progress("JSON / CSV 已导出")
			}
			return out, err
		case "records.share":
			out, err := tx.exportShare(p.UID)
			if err == nil {
				progress("已导出 " + filepath.Base(out.Path))
			}
			return out, err
		case "records.import":
			defer e.invalidate()
			return tx.importFiles(p.Paths)
		case "archive.backup":
			path, err := tx.backup("")
			if err == nil && path.Path == "" {
				err = errors.New("尚未找到本地招募归档，请先抓取或导入记录")
			}
			return path, err
		case "uid.save":
			defer e.invalidate()
			return tx.saveUID(p.UID)
		case "accounts.create":
			_, err = tx.createAccount(p.UID, p.Name)

		case "accounts.switch":
			err = tx.switchAccount(p.Key)
		case "accounts.rename":
			err = tx.renameAccount(p.Key, p.Name)
		case "accounts.remove":
			err = tx.removeAccount(p.Key)
		case "accounts.merge":
			err = tx.mergeAccounts(p.Key, p.Target)
		default:
			return nil, errors.New("不支持的请求")
		}
		e.invalidate()
		return OKResult{err == nil}, err
	})
}
