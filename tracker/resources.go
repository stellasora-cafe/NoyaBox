package tracker

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

func (e *engine) memoryNames(ctx context.Context, pid int, cat *catalogView) (map[int]string, error) {
	snapshot, err := transactionResult(ctx, e.store, (*storageTx).snapshot)
	if err != nil {
		return nil, err
	}
	missing := map[int]bool{}
	for _, g := range snapshot.Groups {
		for _, id := range g.Ids {
			if _, known := cat.items[id]; !known && cat.ItemKind(id) != "unknown" {
				missing[id] = true
			}
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	processes, err := e.reader.Processes(ctx)
	if err != nil {
		return nil, err
	}
	if pid == 0 && len(processes) == 1 {
		pid = processes[0].PID
	}
	for _, proc := range processes {
		if proc.PID != pid || !strings.EqualFold(proc.Name, cat.profile.ClientNames[0]) {
			continue
		}
		session, err := e.reader.Open(ctx, pid)
		if err != nil {
			return nil, err
		}
		defer session.Close()
		ids := make([]int, 0, len(missing))
		for id := range missing {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		return session.ItemNames(ctx, ids)
	}
	return nil, nil
}

func (e *engine) syncResources(ctx context.Context, pid int, progress func(string)) (ResourcesSyncResult, error) {
	if !e.resourceGate.TryLock() {
		return ResourcesSyncResult{Pending: true}, nil
	}
	defer e.resourceGate.Unlock()
	for range 3 {
		if err := ctx.Err(); err != nil {
			return ResourcesSyncResult{}, err
		}
		_, _, cat := e.server()
		names, readErr := e.memoryNames(ctx, pid, cat)
		if ctx.Err() != nil {
			return ResourcesSyncResult{}, ctx.Err()
		}
		if readErr != nil {
			progress("游戏配置表补名字未完成：" + safeMessage(readErr.Error()))
		}
		e.mu.Lock()
		if e.catalog != cat {
			e.mu.Unlock()
			continue
		}
		next, count := cat.registerItemNames(names)
		if count > 0 {
			e.catalog, e.view = next, nil
		}
		e.mu.Unlock()
		if count > 0 {
			progress(fmt.Sprintf("从游戏配置表补全 %d 个名字（离线可用）", count))
		}
		result := ResourcesSyncResult{Offline: e.offline}
		refreshed := next
		var err error
		if !e.offline {
			refreshed, result, err = e.store.refreshCatalog(ctx, next, e.dataURL, e.dataClient)
		}
		e.mu.Lock()
		if e.catalog != next {
			e.mu.Unlock()
			continue
		}
		if err == nil && refreshed != next {
			e.catalog, e.view = refreshed, nil
		}
		e.mu.Unlock()
		if readErr != nil {
			result.Failed++
		}
		result.NamesFromGame = count
		return result, err
	}
	return ResourcesSyncResult{Deferred: true}, nil
}
