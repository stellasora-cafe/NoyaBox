package tracker

import (
	"context"
	"errors"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"strings"
	"time"
)

func (e *engine) server() (serverProfile, bool, *catalogView) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.profile, e.manual, e.catalog
}

// All server changes serialize with archive transactions. Readers keep an immutable catalog.
func (e *engine) changeServer(tx *storageTx, key string, manual bool) error {
	profile, ok := serverProfiles[strings.ToLower(strings.TrimSpace(key))]
	if !ok {
		return errors.New("服务器无效")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	catalog := e.catalog
	if profile.Key != e.profile.Key {
		var err error
		catalog, err = loadCatalog(tx.root, profile)
		if err != nil {
			return err
		}
	}
	if err := tx.saveServer(profile.Key, manual); err != nil {
		return err
	}
	e.profile, e.manual, e.catalog, e.view = profile, manual, catalog, nil
	return nil
}
func (e *engine) setServer(ctx context.Context, key string, manual bool) error {
	return e.store.transaction(ctx, func(tx *storageTx) error { return e.changeServer(tx, key, manual) })
}

func (e *engine) openSelected(ctx context.Context, pid int) (gameSession, *catalogView, error) {
	if pid <= 0 {
		return nil, nil, errors.New("请选择具体游戏进程")
	}
	processes, err := e.reader.Processes(ctx)
	if err != nil {
		return nil, nil, err
	}
	var name string
	for _, p := range processes {
		if p.PID == pid {
			name = p.Name
			break
		}
	}
	if !strings.EqualFold(name, "xtlr.exe") && !strings.EqualFold(name, "StellaSora.exe") {
		return nil, nil, errors.New("所选游戏进程已退出，请重新选择")
	}
	var cat *catalogView
	err = e.store.transaction(ctx, func(tx *storageTx) error {
		current, _, _ := e.server()
		selected, _ := resolveRunning(current.Key, []string{name})
		if selected.Key != current.Key {
			if err := e.changeServer(tx, selected.Key, false); err != nil {
				return err
			}
		}
		_, _, cat = e.server()
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	session, err := e.reader.Open(ctx, pid)
	return session, cat, err
}

func (e *engine) verify(ctx context.Context, session gameSession, pid int, created uint64, allowUnbound bool) (identity, error) {
	hint, err := transactionResult(ctx, e.store, func(tx *storageTx) (string, error) { return tx.uidField(), nil })
	if err != nil {
		return identity{}, err
	}
	id, err := session.VerifyUID(ctx, hint)
	if id.CreationTime != 0 && id.CreationTime != created {
		return id, errors.New("游戏进程已重新启动，请重新选择")
	}
	if err != nil {
		if !allowUnbound || id.Ambiguous || ctx.Err() != nil {
			return id, err
		}
		previous, lookupErr := transactionResult(ctx, e.store, func(tx *storageTx) (string, error) {
			return tx.sessionUID(pid, created)
		})
		if lookupErr != nil {
			return identity{}, lookupErr
		}
		if previous != "" {
			return id, err
		}
		return identity{CreationTime: created}, nil
	}
	id.CreationTime = created
	err = e.store.transaction(ctx, func(tx *storageTx) error { return tx.checkSession(pid, id) })
	return id, err
}

func (e *engine) verifyReopened(ctx context.Context, pid int, created uint64, allowUnbound bool) (identity, error) {
	session, err := e.reader.Open(ctx, pid)
	if err != nil {
		return identity{}, err
	}
	defer session.Close()
	stamp, err := session.CreationTime()
	if err != nil {
		return identity{}, err
	}
	if stamp != created {
		return identity{}, errors.New("游戏进程已重新启动，已停止保存")
	}
	return e.verify(ctx, session, pid, created, allowUnbound)
}

func (e *engine) capture(ctx context.Context, pid int, progress func(string)) (CaptureResult, error) {
	var out CaptureResult
	session, cat, err := e.openSelected(ctx, pid)
	if err != nil {
		return out, err
	}
	defer session.Close()
	created, err := session.CreationTime()
	if err != nil {
		return out, err
	}
	before, err := e.verify(ctx, session, pid, created, false)
	if err != nil {
		return out, err
	}

	profile := cat.profile
	var lang string
	var langErr error
	if profile.Key != "cn" {
		budget, cancel := context.WithTimeout(ctx, 12*time.Second)
		lang, _, langErr = session.Language(budget, profile.APILang)
		cancel()
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if langErr == nil && lang != "" {
		err = e.store.transaction(ctx, func(tx *storageTx) error {
			current, manual, _ := e.server()
			if current.Key != profile.Key {
				return errors.New("读取期间区服已切换，请重新抓取")
			}
			key, msg := resolveDetected(current.Key, lang, manual)
			if msg != "" {
				progress(msg)
			}
			if key != current.Key {
				if err := e.changeServer(tx, key, false); err != nil {
					return err
				}
				profile = serverProfiles[key]
			}
			return nil
		})
		if err != nil {
			return out, err
		}
	}
	evidence.Phase(ctx, "tracker", "read")
	evidence.Note(ctx, evidence.Step{Detail: "游戏会话"})
	progress("正在读取招募记录")
	data, err := session.History(ctx, profile)
	if err != nil {
		return out, err
	}
	after, err := e.verifyReopened(ctx, pid, created, false)
	if err != nil {
		return out, err
	}
	if before.UID != after.UID {
		return out, errors.New("游戏账号已切换，已停止保存")
	}
	evidence.Phase(ctx, "tracker", "database")
	out, err = transactionResult(ctx, e.store, func(tx *storageTx) (CaptureResult, error) { return tx.commitCapture(pid, after, data) })
	if err != nil {
		return out, err
	}
	e.invalidate()
	e.changed()
	evidence.Note(ctx, evidence.Step{Metrics: map[string]int64{"records": int64(out.Pulls)}})
	resources, err := e.syncResources(ctx, pid, progress)
	if err == nil && resources.Failed > 0 {
		err = errors.New("部分资源未能补全")
	}
	if err != nil {
		evidence.Note(ctx, evidence.Step{Level: "WARN", Result: "partial", Detail: err.Error()})
		warning := "本地归档已保存；资源补全未完成：" + safeMessage(err.Error())
		out.Warnings = append(out.Warnings, warning)
		progress(warning)
	}
	return out, nil
}

func (e *engine) readUID(ctx context.Context, pid int) (UIDResult, error) {
	session, _, err := e.openSelected(ctx, pid)
	if err != nil {
		return UIDResult{}, err
	}
	defer session.Close()
	created, err := session.CreationTime()
	if err != nil {
		return UIDResult{}, err
	}
	id, err := e.verify(ctx, session, pid, created, false)
	if err != nil {
		return UIDResult{}, err
	}
	return transactionResult(ctx, e.store, func(tx *storageTx) (UIDResult, error) {
		if err := tx.checkSession(pid, id); err != nil {
			return UIDResult{}, err
		}
		result, err := tx.saveUID(id.UID)
		if err == nil {
			err = tx.saveUIDField(tx.state.Active, id.Field)
			e.invalidate()
		}
		return result, err
	})
}

func (e *engine) readGameCache(ctx context.Context, method string, pid int, progress func(string)) (any, error) {
	session, cat, err := e.openSelected(ctx, pid)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	created, err := session.CreationTime()
	if err != nil {
		return nil, err
	}
	before, err := e.verify(ctx, session, pid, created, true)
	if err != nil {
		return nil, err
	}
	var rows []AffinityEntry
	var characters []Character
	if method == "affinity.read" {
		rows, err = session.Affinity(ctx, cat)
	} else {
		characters, err = session.Roster(ctx, cat, progress)
	}
	if err != nil {
		return nil, err
	}
	after, err := e.verifyReopened(ctx, pid, created, before.UID == "")
	if err != nil {
		return nil, err
	}
	if before.UID != after.UID {
		return nil, errors.New("读取期间账号标识发生变化，请重试")
	}
	uid := before.UID
	return transactionResult(ctx, e.store, func(tx *storageTx) (any, error) {
		current, err := tx.sessionUID(pid, created)
		if err != nil {
			return nil, err
		}
		if current != uid {
			return nil, errors.New("游戏账号已切换，已停止保存")
		}
		if method == "affinity.read" {
			return tx.saveAffinity(uid, rows)
		}
		return tx.saveRoster(uid, characters)
	})
}
