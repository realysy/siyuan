// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/88250/gulu"
	"github.com/88250/lute/ast"
	"github.com/fsnotify/fsnotify"
	"github.com/siyuan-note/logging"
	"github.com/siyuan-note/siyuan/kernel/sql"
	"github.com/siyuan-note/siyuan/kernel/treenode"
	"github.com/siyuan-note/siyuan/kernel/util"
)

const (
	// dataWatchRemoveGrace 避免删除并重建文件时产生短暂的移除。
	dataWatchRemoveGrace = 10 * time.Second
	// dataWatchBoxRemoveGrace 等待更长时间再处理笔记本目录消失，兼容外接磁盘暂时不可用。
	dataWatchBoxRemoveGrace = 30 * time.Minute
	// dataWatchEventDebounce 合并同一批 git 签出产生的连续事件。
	dataWatchEventDebounce = 300 * time.Millisecond
	// dataWatchEventMaxDelay 限制持续写入时一直等待防抖，保证变更能及时处理。
	dataWatchEventMaxDelay = 2 * time.Second
	// dataWatchRetryTick 检查延时重试和删除宽限期，不读取目录。
	dataWatchRetryTick = 2 * time.Second
	dataWatchRetryBase = 5 * time.Second
	dataWatchRetryMax  = 30 * time.Minute
	// dataWatchRetryMaxCount 限制退避次数，避免计数无限增长。
	dataWatchRetryMaxCount = 20
	// dataWatchIndexChunk 分批索引，关闭内核时可以快速退出。
	dataWatchIndexChunk = 16
	// dataWatchStateSaveInterval 限制快照落盘频率，减少后台磁盘写入。
	dataWatchStateSaveInterval = 10 * time.Minute
	// dataWatchPollInterval 仅在文件事件不可用时使用的兜底全量扫描间隔。
	dataWatchPollInterval = 30 * time.Second
	dataWatchStateVersion = 2
	dataWatchStateLimit   = 128 << 20
)

var (
	dataWatchMu   sync.Mutex
	dataWatchStop chan struct{}
	dataWatchDone chan struct{}

	// dataWatchLastEventUnixNano 记录监听器最近一次收到相关文件事件的时间。
	// 外部工具（例如 git 签出）会逐个替换文档源，读取端可据此短暂重试瞬时缺失。
	dataWatchLastEventUnixNano atomic.Int64
)

// dataWatchTransientReadWindow 是读取端判断外部文件事件仍可能进行中的时间窗口。
const dataWatchTransientReadWindow = 2 * time.Second

func markDataWatchActivity() {
	dataWatchLastEventUnixNano.Store(time.Now().UnixNano())
}

func dataWatchRecentlyActive(window time.Duration) bool {
	at := dataWatchLastEventUnixNano.Load()
	return 0 != at && time.Since(time.Unix(0, at)) <= window
}

// dataWatchNotifier 抽象文件事件通知，便于在不受支持的平台退回周期扫描。
type dataWatchNotifier interface {
	add(path string) error
	remove(path string) error
	close() error
	events() <-chan fsnotify.Event
	errors() <-chan error
}

// dataWatchState 是跨启动保存的文档元数据快照。
type dataWatchState struct {
	Version int                           `json:"version"`
	Boxes   map[string]bool               `json:"boxes"` // 笔记本 ID -> 是否关闭
	Files   map[string]util.DataFileStamp `json:"files"`
}

type dataWatcher struct {
	stop chan struct{}

	stamps            map[string]util.DataFileStamp
	missingSince      map[string]time.Time
	boxes             map[string]bool // 笔记本 ID -> 是否关闭
	presentBoxes      map[string]bool // 本轮列举到的笔记本 ID -> 是否关闭
	boxesMissingSince map[string]time.Time
	seedBoxes         map[string]bool
	retryAt           map[string]time.Time
	retryCount        map[string]int

	stateLoaded    bool
	initialized    bool
	dirty          bool
	lastStateSaved time.Time

	notifier    dataWatchNotifier
	watchedDirs map[string]struct{}
	polling     bool

	// mu 保护事件队列，事件消费协程与主循环会并发访问这些字段。
	mu                 sync.Mutex
	pendingFiles       map[string]struct{}
	pendingDirs        map[string]struct{}
	boxCheckPending    bool
	watchErrorsPending []error
	eventNotify        chan struct{}
	watchErrorNotify   chan struct{}
}

// WatchData 开始监听 data 目录中的外部文档变更。
func WatchData() {
	if util.IsMobileContainer() {
		return
	}

	CloseWatchData()

	stop := make(chan struct{})
	done := make(chan struct{})
	dataWatchMu.Lock()
	dataWatchStop, dataWatchDone = stop, done
	dataWatchMu.Unlock()

	watcher := &dataWatcher{
		stop:              stop,
		stamps:            map[string]util.DataFileStamp{},
		missingSince:      map[string]time.Time{},
		boxes:             map[string]bool{},
		presentBoxes:      map[string]bool{},
		boxesMissingSince: map[string]time.Time{},
		seedBoxes:         map[string]bool{},
		retryAt:           map[string]time.Time{},
		retryCount:        map[string]int{},
		watchedDirs:       map[string]struct{}{},
		pendingFiles:      map[string]struct{}{},
		pendingDirs:       map[string]struct{}{},
		eventNotify:       make(chan struct{}, 1),
		watchErrorNotify:  make(chan struct{}, 1),
	}
	go func() {
		defer close(done)
		watcher.run()
	}()
	logging.LogInfof("watching data directory for external document changes")
}

// CloseWatchData 停止文件事件监听并保存最后一次快照。
func CloseWatchData() {
	dataWatchMu.Lock()
	stop, done := dataWatchStop, dataWatchDone
	dataWatchStop, dataWatchDone = nil, nil
	if nil != stop {
		close(stop)
	}
	dataWatchMu.Unlock()

	if nil == done {
		return
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		logging.LogWarnf("stop data watcher timed out")
	}
}

func (w *dataWatcher) run() {
	w.loadState()
	if err := w.startNotifier(); nil != err {
		logging.LogWarnf("watch data directory with file events failed, use periodic scanning instead: %s", err)
		w.polling = true
	}
	for !w.safeScanFull() {
		if w.stopped() {
			return
		}
		// 启动时同步或全量重建索引可能正在进行，等它结束后再建立基线。
		select {
		case <-w.stop:
			return
		case <-time.After(time.Second):
		}
	}
	if !w.stateLoaded {
		// 没有历史快照时以当前磁盘状态为基准，升级后需要手动重建一次索引。
		logging.LogInfof("created the initial data watch snapshot")
	}
	w.saveState(true)
	w.runLoop()
}

// startNotifier 建立 data 目录和已打开笔记本的递归监听。
func (w *dataWatcher) startNotifier() (err error) {
	notifier, err := newDataWatchNotifier()
	if nil != err {
		return
	}
	w.notifier = notifier
	if err = notifier.add(util.DataDir); nil != err {
		w.closeNotifier()
		return
	}
	w.watchedDirs[util.DataDir] = struct{}{}

	boxes, err := ListNotebooks()
	if nil != err {
		w.closeNotifier()
		return
	}
	for _, box := range boxes {
		if box.Closed {
			continue
		}
		if err = w.addWatchesRecursive(filepath.Join(util.DataDir, box.ID)); nil != err {
			// 保留已经建立的监听，并开启周期扫描兜底，避免一个目录导致整体失效。
			logging.LogWarnf("watch notebook [%s] failed, fall back to periodic scanning: %s", box.ID, err)
			w.polling = true
			return nil
		}
		w.watchBoxConf(box.ID)
	}
	return nil
}

func (w *dataWatcher) closeNotifier() {
	if nil != w.notifier {
		_ = w.notifier.close()
		w.notifier = nil
	}
}

func (w *dataWatcher) events() <-chan fsnotify.Event {
	if nil == w.notifier {
		return nil
	}
	return w.notifier.events()
}

func (w *dataWatcher) watchErrors() <-chan error {
	if nil == w.notifier {
		return nil
	}
	return w.notifier.errors()
}

func (w *dataWatcher) runLoop() {
	defer w.closeNotifier()

	debounce := time.NewTimer(dataWatchEventDebounce)
	debounce.Stop()
	maxDelay := time.NewTimer(dataWatchEventMaxDelay)
	maxDelay.Stop()
	defer debounce.Stop()
	defer maxDelay.Stop()
	retryTicker := time.NewTicker(dataWatchRetryTick)
	defer retryTicker.Stop()
	pollTicker := time.NewTicker(dataWatchPollInterval)
	defer pollTicker.Stop()

	pumpStop := make(chan struct{})
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		w.pumpEvents(pumpStop)
	}()
	defer func() {
		close(pumpStop)
		<-pumpDone
	}()

	burst := false
	flush := func() {
		burst = false
		debounce.Stop()
		maxDelay.Stop()
		w.safeFlush()
	}
	for {
		select {
		case <-w.stop:
			w.saveState(true)
			return
		case <-pumpDone:
			w.saveState(true)
			return
		case <-w.eventNotify:
			if !burst {
				burst = true
				maxDelay.Reset(dataWatchEventMaxDelay)
			}
			debounce.Reset(dataWatchEventDebounce)
		case <-w.watchErrorNotify:
			for _, err := range w.takeWatchErrors() {
				logging.LogErrorf("watch data directory failed: %s", err)
				if errors.Is(err, fsnotify.ErrEventOverflow) {
					// 事件溢出时丢弃队列并全量比对，避免漏掉变更。
					w.safeScanFull()
					w.rebuildWatches()
				}
				w.polling = true
			}
		case <-debounce.C:
			flush()
		case <-maxDelay.C:
			flush()
		case <-retryTicker.C:
			w.markDueBoxCheck(time.Now())
			if !burst {
				w.safeFlush()
			}
		case <-pollTicker.C:
			if w.polling && !burst {
				w.safeScanFull()
			}
		}
	}
}

// pumpEvents 持续消费文件事件和错误通道。
// 主循环在索引、增删监听时可能阻塞，Windows 上 fsnotify 的 Add/Remove 需要事件读取协程应答，
// 事件通道满时会与主循环互相等待，因此事件读取必须独立于主循环。
func (w *dataWatcher) pumpEvents(stop <-chan struct{}) {
	events := w.events()
	errs := w.watchErrors()
	for {
		select {
		case <-stop:
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if w.enqueueEvent(event) {
				w.notifyEvent()
			}
		case err, ok := <-errs:
			if !ok {
				return
			}
			w.queueWatchError(err)
		}
	}
}

func (w *dataWatcher) notifyEvent() {
	if nil == w.eventNotify {
		return
	}
	select {
	case w.eventNotify <- struct{}{}:
	default:
	}
}

func (w *dataWatcher) queueWatchError(err error) {
	w.mu.Lock()
	w.watchErrorsPending = append(w.watchErrorsPending, err)
	w.mu.Unlock()
	if nil == w.watchErrorNotify {
		return
	}
	select {
	case w.watchErrorNotify <- struct{}{}:
	default:
	}
}

func (w *dataWatcher) takeWatchErrors() (ret []error) {
	w.mu.Lock()
	ret = w.watchErrorsPending
	w.watchErrorsPending = nil
	w.mu.Unlock()
	return
}

func (w *dataWatcher) stopped() bool {
	select {
	case <-w.stop:
		return true
	default:
		return false
	}
}

func (w *dataWatcher) safeScanFull() (done bool) {
	defer func() {
		if r := recover(); nil != r {
			logging.LogErrorf("scan data directory failed: %v\n%s", r, logging.ShortStack())
			done = true
		}
	}()
	return w.scanFull()
}

func (w *dataWatcher) safeFlush() {
	defer func() {
		if r := recover(); nil != r {
			logging.LogErrorf("process data directory changes failed: %v\n%s", r, logging.ShortStack())
			w.safeScanFull()
		}
	}()
	w.flushPending()
}

// enqueueEvent 过滤 data 目录事件，只保留文档源、目录和笔记本配置变更。
func (w *dataWatcher) enqueueEvent(event fsnotify.Event) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	name := filepath.Clean(event.Name)
	rel, err := filepath.Rel(util.DataDir, name)
	if nil != err {
		return false
	}
	rel = filepath.ToSlash(rel)
	if "." == rel || "" == rel || strings.HasPrefix(rel, "..") {
		return false
	}

	parts := strings.Split(rel, "/")
	if !ast.IsNodeIDPattern(parts[0]) {
		// data 根目录下的 storage 等非笔记本目录。
		return false
	}
	if 1 == len(parts) {
		if 0 != event.Op&(fsnotify.Create|fsnotify.Rename|fsnotify.Remove) {
			w.boxCheckPending = true
			markDataWatchActivity()
			return true
		}
		return false
	}
	if ".siyuan" == parts[1] {
		if 3 == len(parts) && "conf.json" == parts[2] {
			w.boxCheckPending = true
			markDataWatchActivity()
			return true
		}
		return false
	}
	for _, part := range parts[1:] {
		if util.IsReservedFilename(part) {
			return false
		}
	}

	if strings.HasSuffix(name, ".sy") {
		w.pendingFiles[name] = struct{}{}
		markDataWatchActivity()
		return true
	}
	if 0 != event.Op&(fsnotify.Create|fsnotify.Rename|fsnotify.Remove) {
		w.pendingDirs[name] = struct{}{}
		markDataWatchActivity()
		return true
	}
	return false
}

// broadcastExternalIndexResult 复用同步后的前端刷新事件。
// 空切片必须序列化为 [] 而不是 null，前端 reloadSync 会直接调用 removeRootIDs.includes。
func broadcastExternalIndexResult(upsertRootIDs, removeRootIDs []string) {
	if nil == upsertRootIDs {
		upsertRootIDs = []string{}
	}
	if nil == removeRootIDs {
		removeRootIDs = []string{}
	}
	util.BroadcastByType("main", "syncMergeResult", 0, "", map[string]any{
		"upsertRootIDs": upsertRootIDs,
		"removeRootIDs": removeRootIDs,
		"autoIndex":     true,
	})
}

// flushPending 处理已排队的事件、延时重试和删除宽限期。
func (w *dataWatcher) flushPending() {
	if w.stopped() {
		return
	}
	if isSyncing.Load() || isBootSyncing.Load() || isFlushing.Load() {
		// 同步和全量重建索引会自行更新索引并推送刷新事件，保留队列稍后处理。
		return
	}

	var upsertRootIDs, removeRootIDs []string
	changed := false

	if w.takeBoxCheckPending() {
		if w.scanBoxes() {
			changed = true
		}
	}

	files := w.takePendingFiles()
	if 0 < len(files) {
		// 先把编辑器里尚未落盘的内容写入磁盘，避免重载时丢失本地修改。
		FlushTxQueue()
		ups, removes := w.applyFileCandidates(files)
		upsertRootIDs = append(upsertRootIDs, ups...)
		removeRootIDs = append(removeRootIDs, removes...)
	}
	// 事件驱动的笔记本变更在这里建立基线，全量扫描会自行处理。
	w.seedPendingBoxes()

	for dir := range w.takePendingDirs() {
		if w.stopped() {
			return
		}
		info, err := os.Stat(dir)
		if nil != err {
			w.markMissingUnder(dir)
			continue
		}
		if !info.IsDir() {
			continue
		}
		boxID := util.BoxIDFromDataPath(dir)
		if "" == boxID {
			w.mu.Lock()
			w.boxCheckPending = true
			w.mu.Unlock()
			continue
		}
		if closed, known := w.boxes[boxID]; !known || closed {
			continue
		}
		if err = w.addWatchesRecursive(dir); nil != err {
			logging.LogWarnf("watch data directory [%s] failed, fall back to periodic scanning: %s", dir, err)
			w.polling = true
		}
		ups, removes := w.scanDataDir(dir)
		upsertRootIDs = append(upsertRootIDs, ups...)
		removeRootIDs = append(removeRootIDs, removes...)
	}

	removeRootIDs = append(removeRootIDs, w.processRemovals(time.Now())...)
	ups, removes := w.processRetries(time.Now())
	upsertRootIDs = append(upsertRootIDs, ups...)
	removeRootIDs = append(removeRootIDs, removes...)

	if 0 < len(upsertRootIDs)+len(removeRootIDs) {
		sql.FlushQueue()
		// 与同步流程保持一致：先触发文档树重载，再复用同步后的前端刷新事件，重载受影响的编辑器、大纲和反链。
		ReloadFiletree()
		broadcastExternalIndexResult(upsertRootIDs, removeRootIDs)
		logging.LogInfof("indexed external document changes [upsert=%d, remove=%d]", len(upsertRootIDs), len(removeRootIDs))
		changed = true
	}

	if changed {
		w.dirty = true
		// 后台索引成功后立即保存快照，但至少间隔 dataWatchStateSaveInterval，避免频繁写盘。
		if time.Since(w.lastStateSaved) >= dataWatchStateSaveInterval {
			w.saveState(true)
		}
	}
}

func (w *dataWatcher) takeBoxCheckPending() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	check := w.boxCheckPending
	w.boxCheckPending = false
	return check
}

func (w *dataWatcher) takePendingFiles() map[string]struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if 0 == len(w.pendingFiles) {
		return nil
	}
	files := w.pendingFiles
	w.pendingFiles = map[string]struct{}{}
	return files
}

func (w *dataWatcher) takePendingDirs() map[string]struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if 0 == len(w.pendingDirs) {
		return nil
	}
	dirs := w.pendingDirs
	w.pendingDirs = map[string]struct{}{}
	return dirs
}

// applyFileCandidates 把单个文件事件转换为快照比较。
func (w *dataWatcher) applyFileCandidates(files map[string]struct{}) (upsertRootIDs, removeRootIDs []string) {
	now := time.Now()
	current := make(map[string]util.DataFileStamp, len(files))
	for name := range files {
		key, ok := dataWatchKeyOfAbsPath(name)
		if !ok {
			continue
		}
		boxID, _, _ := parseDataWatchKey(key)
		if closed, known := w.boxes[boxID]; !known || closed {
			continue
		}
		info, err := os.Stat(name)
		if nil != err {
			w.markMissing(key, now)
			continue
		}
		current[key] = util.DataFileStampOf(info)
	}
	if 0 == len(current) {
		return
	}
	return w.applyDataChanges(current, func(key string) bool {
		_, ok := current[key]
		return ok
	}, now)
}

// scanDataDir 处理新建、移动或事件溢出后的目录子树。
func (w *dataWatcher) scanDataDir(dir string) (upsertRootIDs, removeRootIDs []string) {
	boxID := util.BoxIDFromDataPath(dir)
	if "" == boxID {
		return
	}
	boxDir := filepath.Join(util.DataDir, boxID)
	stamps, err := listDocumentStampsInDir(dir, boxDir)
	if nil != err {
		logging.LogWarnf("list documents in [%s] failed: %s", dir, err)
		return
	}
	if 0 == len(stamps) {
		return
	}
	relDir, err := filepath.Rel(boxDir, dir)
	if nil != err {
		return
	}
	relDir = "/" + filepath.ToSlash(relDir)
	if "/." == relDir {
		relDir = "/"
	}
	if "/" != relDir && !strings.HasSuffix(relDir, "/") {
		relDir += "/"
	}
	prefix := boxID + relDir
	current := make(map[string]util.DataFileStamp, len(stamps))
	for rel, stamp := range stamps {
		current[boxID+rel] = stamp
	}
	return w.applyDataChanges(current, func(key string) bool {
		return strings.HasPrefix(key, prefix)
	}, time.Now())
}

// applyDataChanges 比对一个范围并与快照合并，成功索引后才更新基线。
func (w *dataWatcher) applyDataChanges(current map[string]util.DataFileStamp, inScope func(string) bool, now time.Time) (upsertRootIDs, removeRootIDs []string) {
	scoped := make(map[string]util.DataFileStamp, len(current))
	for key, stamp := range current {
		if inScope(key) {
			scoped[key] = stamp
		}
	}
	prev := make(map[string]util.DataFileStamp, len(scoped))
	for key, stamp := range w.stamps {
		if inScope(key) {
			prev[key] = stamp
		}
	}
	changedKeys, removedKeys := diffDataWatchSnapshot(prev, scoped, w.missingSince, now, dataWatchRemoveGrace)
	upsertRootIDs = w.indexDataFiles(changedKeys, now)
	removeRootIDs = w.removeDataFiles(removedKeys, now)
	return
}

// indexDataFiles 分批索引变更文档。失败的源保留在重试队列中，不会写入基线。
func (w *dataWatcher) indexDataFiles(keys []string, now time.Time) (upsertRootIDs []string) {
	if 0 == len(keys) {
		return
	}
	sort.Strings(keys)
	for start := 0; start < len(keys); start += dataWatchIndexChunk {
		if w.stopped() {
			// 关闭内核时保留未处理文件的旧基线，下次启动重新比较。
			return
		}
		end := min(start+dataWatchIndexChunk, len(keys))
		upsertRootIDs = append(upsertRootIDs, w.indexDataFileChunk(keys[start:end], now)...)
	}
	return
}

func (w *dataWatcher) indexDataFileChunk(keys []string, now time.Time) (upsertRootIDs []string) {
	fresh := make(map[string]util.DataFileStamp, len(keys))
	var toIndex []string
	for _, key := range keys {
		absPath := dataWatchAbsPath(key)
		info, err := os.Stat(absPath)
		if nil != err {
			w.markMissing(key, now)
			continue
		}
		stamp := util.DataFileStampOf(info)
		if old, ok := w.stamps[key]; ok && old == stamp {
			// 重复事件，或者文件已回退到索引对应的版本。
			w.clearRetry(key)
			delete(w.missingSince, key)
			continue
		}
		if writeStamp, ok := util.DataFileWriteStamp(absPath); ok && writeStamp == stamp {
			// 内核自身写入，索引已由编辑事务更新。
			util.ForgetDataFileWrite(absPath)
			w.stamps[key] = stamp
			w.clearRetry(key)
			delete(w.missingSince, key)
			continue
		}
		if _, _, ok := parseDataWatchKey(key); !ok {
			continue
		}
		fresh[key] = stamp
		toIndex = append(toIndex, "/"+key)
	}
	if 0 == len(toIndex) {
		return
	}

	rootIDs, failed := upsertIndexesWithoutStatus(toIndex)
	upsertRootIDs = rootIDs
	failedKeys := make(map[string]struct{}, len(failed))
	for _, failedPath := range failed {
		if key, ok := dataWatchKeyOfIndexPath(failedPath); ok {
			failedKeys[key] = struct{}{}
		}
	}
	for key, stamp := range fresh {
		if _, ok := failedKeys[key]; ok {
			w.scheduleRetry(key)
			continue
		}
		w.stamps[key] = stamp
		w.clearRetry(key)
		delete(w.missingSince, key)
	}
	return
}

// removeDataFiles 分批移除过期文档，移除后立即更新基线。
func (w *dataWatcher) removeDataFiles(keys []string, now time.Time) (removeRootIDs []string) {
	if 0 == len(keys) {
		return
	}
	sort.Strings(keys)
	for start := 0; start < len(keys); start += dataWatchIndexChunk {
		if w.stopped() {
			return
		}
		end := min(start+dataWatchIndexChunk, len(keys))
		var removable, paths []string
		for _, key := range keys[start:end] {
			if _, err := os.Stat(dataWatchAbsPath(key)); nil == err {
				// 删除宽限期后文件重新出现，保留基线交给变更流程重新比较。
				delete(w.missingSince, key)
				w.retryAt[key] = now
				delete(w.retryCount, key)
				continue
			}
			removable = append(removable, key)
			paths = append(paths, "/"+key)
		}
		if 0 == len(removable) {
			continue
		}
		removeRootIDs = append(removeRootIDs, removeIndexesWithoutStatusAtPath(filterRemovedDataFiles(paths))...)
		for _, key := range removable {
			delete(w.stamps, key)
			delete(w.missingSince, key)
			w.clearRetry(key)
		}
	}
	return
}

// processRemovals 处理事件驱动的删除，确认宽限期和文件确实不存在后再移除。
func (w *dataWatcher) processRemovals(now time.Time) (removeRootIDs []string) {
	if 0 == len(w.missingSince) {
		return
	}
	var due []string
	for key, since := range w.missingSince {
		if now.Sub(since) < dataWatchRemoveGrace {
			continue
		}
		if _, err := os.Stat(dataWatchAbsPath(key)); nil == err {
			delete(w.missingSince, key)
			w.retryAt[key] = now
			delete(w.retryCount, key)
			continue
		}
		due = append(due, key)
	}
	return w.removeDataFiles(due, now)
}

// processRetries 重新尝试之前失败的索引，退避间隔逐次加倍。
func (w *dataWatcher) processRetries(now time.Time) (upsertRootIDs, removeRootIDs []string) {
	if 0 == len(w.retryAt) {
		return
	}
	var due []string
	for key, at := range w.retryAt {
		if !now.Before(at) {
			due = append(due, key)
		}
	}
	if 0 == len(due) {
		return
	}
	current := make(map[string]util.DataFileStamp, len(due))
	for _, key := range due {
		delete(w.retryAt, key)
		info, err := os.Stat(dataWatchAbsPath(key))
		if nil != err {
			w.markMissing(key, now)
			continue
		}
		current[key] = util.DataFileStampOf(info)
	}
	if 0 == len(current) {
		return
	}
	return w.applyDataChanges(current, func(key string) bool {
		_, ok := current[key]
		return ok
	}, now)
}

func (w *dataWatcher) scheduleRetry(key string) {
	count := w.retryCount[key] + 1
	if dataWatchRetryMaxCount < count {
		count = dataWatchRetryMaxCount
	}
	delay := dataWatchRetryBase
	for i := 1; i < count; i++ {
		delay *= 2
		if dataWatchRetryMax <= delay {
			delay = dataWatchRetryMax
			break
		}
	}
	w.retryCount[key] = count
	w.retryAt[key] = time.Now().Add(delay)
}

func (w *dataWatcher) clearRetry(key string) {
	delete(w.retryAt, key)
	delete(w.retryCount, key)
}

func (w *dataWatcher) markMissing(key string, now time.Time) {
	if _, ok := w.missingSince[key]; !ok {
		w.missingSince[key] = now
	}
}

func (w *dataWatcher) markMissingUnder(dir string) {
	now := time.Now()
	prefix := filepath.Clean(dir) + string(os.PathSeparator)
	for key := range w.stamps {
		absPath := filepath.Clean(dataWatchAbsPath(key))
		if absPath == filepath.Clean(dir) || strings.HasPrefix(absPath, prefix) {
			w.markMissing(key, now)
		}
	}
	w.removeWatchesUnder(dir)
}

// scanFull 全量比对所有打开的笔记本，用于启动、事件溢出和周期兜底。
// 同步或全量重建索引期间返回 false，调用方应稍后重试。
func (w *dataWatcher) scanFull() (done bool) {
	if w.stopped() {
		return false
	}
	if isSyncing.Load() || isBootSyncing.Load() || isFlushing.Load() {
		return false
	}
	// 扫描开始前清空排队事件：扫描期间到达的事件留在队列中，等下一轮处理，避免丢失。
	w.mu.Lock()
	w.pendingFiles = map[string]struct{}{}
	w.pendingDirs = map[string]struct{}{}
	w.boxCheckPending = false
	w.mu.Unlock()
	w.scanBoxes()

	now := time.Now()
	var upsertRootIDs, removeRootIDs []string
	for _, boxID := range w.openBoxIDs() {
		if w.stopped() {
			return true
		}
		if w.seedBoxes[boxID] {
			w.seedBox(boxID)
			continue
		}
		boxDir := filepath.Join(util.DataDir, boxID)
		stamps, err := listBoxDocumentStamps(boxDir)
		if nil != err {
			logging.LogWarnf("list notebook [%s] documents for external changes failed: %s", boxID, err)
			// 读取失败时保留上次快照，避免把临时 IO 错误当作文档删除。
			continue
		}
		current := make(map[string]util.DataFileStamp, len(stamps))
		for rel, stamp := range stamps {
			current[boxID+rel] = stamp
		}
		ups, removes := w.applyDataChanges(current, func(key string) bool {
			return strings.HasPrefix(key, boxID+"/")
		}, now)
		upsertRootIDs = append(upsertRootIDs, ups...)
		removeRootIDs = append(removeRootIDs, removes...)
	}

	if 0 < len(upsertRootIDs)+len(removeRootIDs) {
		sql.FlushQueue()
		// 与同步流程保持一致：先触发文档树重载，再复用同步后的前端刷新事件，重载受影响的编辑器、大纲和反链。
		ReloadFiletree()
		broadcastExternalIndexResult(upsertRootIDs, removeRootIDs)
		logging.LogInfof("indexed external document changes [upsert=%d, remove=%d]", len(upsertRootIDs), len(removeRootIDs))
		w.dirty = true
	}
	return true
}

// markDueBoxCheck 在待确认删除的笔记本过了宽限期后安排复查。
// 事件模式下没有周期全量扫描，笔记本目录消失后需要主动触发一次笔记本列表比对。
func (w *dataWatcher) markDueBoxCheck(now time.Time) (due bool) {
	if 0 == len(w.boxesMissingSince) {
		return false
	}
	for _, since := range w.boxesMissingSince {
		if now.Sub(since) >= dataWatchBoxRemoveGrace {
			due = true
			break
		}
	}
	if !due {
		return false
	}
	w.mu.Lock()
	w.boxCheckPending = true
	w.mu.Unlock()
	return true
}

// scanBoxes 比对笔记本列表，处理外部新增、关闭和删除。
func (w *dataWatcher) scanBoxes() (changed bool) {
	boxes, err := ListNotebooks()
	if nil != err {
		logging.LogWarnf("scan data directory for external changes failed: %s", err)
		return false
	}

	now := time.Now()
	currentBoxes := make(map[string]bool, len(boxes))
	for _, box := range boxes {
		currentBoxes[box.ID] = box.Closed
	}

	if !w.initialized && !w.stateLoaded {
		for boxID, closed := range currentBoxes {
			w.boxes[boxID] = closed
			if !closed {
				w.seedBoxes[boxID] = true
				w.ensureBoxWatches(boxID)
			} else {
				w.watchBoxConf(boxID)
			}
		}
	} else {
		for _, box := range boxes {
			boxID := box.ID
			prevClosed, known := w.boxes[boxID]
			if !known {
				w.boxes[boxID] = box.Closed
				delete(w.boxesMissingSince, boxID)
				if !box.Closed {
					// 新出现的笔记本在挂载/索引后以当前文件状态为基线。
					w.seedBoxes[boxID] = true
				}
				if w.handleNewBox(boxID, box.Closed) {
					changed = true
					if !box.Closed {
						w.ensureBoxWatches(boxID)
					}
				}
				if box.Closed {
					w.watchBoxConf(boxID)
				}
				continue
			}
			if prevClosed && !box.Closed {
				// 笔记本可能由外部工具从不可用变为可用，确保已完成挂载和索引后再建立基线。
				existed := hasIndexedDocuments(boxID)
				if indexErr := ensureBoxIndexed(boxID); nil != indexErr {
					logging.LogWarnf("index externally opened notebook [%s] failed: %s", boxID, indexErr)
				} else {
					w.seedBoxes[boxID] = true
					if openedBox := Conf.Box(boxID); nil != openedBox {
						evt := util.NewCmdResult("mount", 0, util.PushModeBroadcast)
						evt.Data = map[string]any{"box": openedBox, "existed": existed}
						util.PushEvent(evt)
						logging.LogInfof("detected externally opened notebook [%s]", boxID)
						changed = true
					}
				}
				w.ensureBoxWatches(boxID)
			}
			if !prevClosed && box.Closed {
				// 外部关闭与界面关闭保持一致：先落盘待写入事务，再清理索引、监听并通知前端。
				FlushTxQueue()
				w.dropBox(boxID)
				databaseIndexDataLock.Lock()
				unindex(boxID)
				databaseIndexDataLock.Unlock()
				sql.FlushQueue()
				evt := util.NewCmdResult("closeBox", 0, util.PushModeBroadcast)
				evt.Data = map[string]any{"box": boxID}
				util.PushEvent(evt)
				logging.LogInfof("detected externally closed notebook [%s]", boxID)
				changed = true
			}
			if box.Closed {
				// 关闭的笔记本保留配置目录监听，外部重新打开时才能立即发现。
				w.watchBoxConf(boxID)
			}
			w.boxes[boxID] = box.Closed
			delete(w.boxesMissingSince, boxID)
		}
	}
	w.initialized = true
	w.presentBoxes = currentBoxes

	for boxID := range w.boxes {
		if _, ok := currentBoxes[boxID]; ok {
			continue
		}
		since, ok := w.boxesMissingSince[boxID]
		if !ok {
			w.boxesMissingSince[boxID] = now
			continue
		}
		if now.Sub(since) < dataWatchBoxRemoveGrace {
			continue
		}
		if gulu.File.IsDir(filepath.Join(util.DataDir, boxID)) {
			// 目录仍在但笔记本暂时不可用（例如配置读取失败），保留索引继续等待。
			continue
		}

		w.dropBox(boxID)
		delete(w.boxes, boxID)
		delete(w.boxesMissingSince, boxID)
		databaseIndexDataLock.Lock()
		unindex(boxID)
		databaseIndexDataLock.Unlock()
		sql.FlushQueue()
		evt := util.NewCmdResult("removeBox", 0, util.PushModeBroadcast)
		evt.Data = map[string]any{"box": boxID}
		util.PushEvent(evt)
		logging.LogInfof("detected externally removed notebook [%s]", boxID)
		changed = true
	}
	return
}

// seedPendingBoxes 为新挂载的笔记本建立基线，避免把已有文档当作外部变更。
func (w *dataWatcher) seedPendingBoxes() {
	for boxID := range w.seedBoxes {
		if closed, known := w.boxes[boxID]; !known || closed {
			delete(w.seedBoxes, boxID)
			continue
		}
		w.seedBox(boxID)
	}
}

func (w *dataWatcher) handleNewBox(boxID string, closed bool) (changed bool) {
	if !closed {
		if indexErr := ensureBoxIndexed(boxID); nil != indexErr {
			logging.LogWarnf("mount externally added notebook [%s] failed: %s", boxID, indexErr)
			// 下轮扫描重新检测，避免笔记本永久停留在未索引状态。
			delete(w.boxes, boxID)
			delete(w.seedBoxes, boxID)
			return false
		}
	}

	box := Conf.GetBox(boxID)
	if nil == box {
		return false
	}
	evt := util.NewCmdResult("createnotebook", 0, util.PushModeBroadcast)
	evt.Data = map[string]any{"box": box}
	util.PushEvent(evt)
	logging.LogInfof("detected externally added notebook [%s]", boxID)
	return true
}

func ensureBoxIndexed(boxID string) (err error) {
	if hasIndexedDocuments(boxID) {
		return nil
	}

	var alreadyMount bool
	if alreadyMount, err = Mount(boxID); nil != err {
		return
	}
	if alreadyMount && !hasIndexedDocuments(boxID) {
		if box := Conf.Box(boxID); nil != box {
			box.Index()
		}
	}
	return nil
}

func hasIndexedDocuments(boxID string) bool {
	return 0 < len(treenode.GetRootBlockIDsByBoxID(boxID))
}

// seedBox 以磁盘当前文件作为基线，不触发索引。用于新挂载的笔记本和首次启动。
func (w *dataWatcher) seedBox(boxID string) {
	stamps, err := listBoxDocumentStamps(filepath.Join(util.DataDir, boxID))
	if nil != err {
		logging.LogWarnf("list notebook [%s] documents for data watch failed: %s", boxID, err)
		// 保留 seed 标记，等下次扫描重试。
		return
	}
	for rel, stamp := range stamps {
		key := boxID + rel
		w.stamps[key] = stamp
		delete(w.missingSince, key)
		w.clearRetry(key)
	}
	delete(w.seedBoxes, boxID)
}

// dropBox 清除笔记本的基线、重试状态和目录监听。
func (w *dataWatcher) dropBox(boxID string) {
	for key := range w.stamps {
		if id, _, ok := parseDataWatchKey(key); ok && id == boxID {
			delete(w.stamps, key)
			delete(w.missingSince, key)
			w.clearRetry(key)
		}
	}
	delete(w.seedBoxes, boxID)
	w.removeWatchesUnder(filepath.Join(util.DataDir, boxID))
}

func (w *dataWatcher) openBoxIDs() (ret []string) {
	for boxID, closed := range w.presentBoxes {
		if !closed {
			ret = append(ret, boxID)
		}
	}
	sort.Strings(ret)
	return
}

// addWatchesRecursive 递归监听目录。文件事件不可用时由周期扫描兜底。
func (w *dataWatcher) addWatchesRecursive(root string) (err error) {
	if nil == w.notifier {
		return nil
	}
	root = filepath.Clean(root)
	if _, ok := w.watchedDirs[root]; ok {
		return nil
	}
	err = filepath.WalkDir(root, func(absPath string, entry fs.DirEntry, walkErr error) error {
		if nil != walkErr {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		if absPath != root && util.IsReservedFilename(entry.Name()) {
			return fs.SkipDir
		}
		if _, ok := w.watchedDirs[absPath]; ok {
			return nil
		}
		if addErr := w.notifier.add(absPath); nil != addErr {
			return addErr
		}
		w.watchedDirs[absPath] = struct{}{}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return
}

func (w *dataWatcher) removeWatchesUnder(dir string) {
	if nil == w.notifier {
		return
	}
	dir = filepath.Clean(dir)
	for watchedDir := range w.watchedDirs {
		if watchedDir == util.DataDir {
			continue
		}
		if watchedDir == dir || strings.HasPrefix(watchedDir, dir+string(os.PathSeparator)) {
			_ = w.notifier.remove(watchedDir)
			delete(w.watchedDirs, watchedDir)
		}
	}
}

func (w *dataWatcher) ensureBoxWatches(boxID string) {
	if nil == w.notifier || w.polling {
		return
	}
	if err := w.addWatchesRecursive(filepath.Join(util.DataDir, boxID)); nil != err {
		logging.LogWarnf("watch notebook [%s] failed, fall back to periodic scanning: %s", boxID, err)
		w.polling = true
		return
	}
	w.watchBoxConf(boxID)
}

// watchBoxConf 单独监听笔记本配置目录。
// 文档目录的递归监听会跳过保留目录，外部修改 conf.json 的 closed 状态依赖这里触发笔记本检查。
func (w *dataWatcher) watchBoxConf(boxID string) {
	if nil == w.notifier {
		return
	}
	dir := filepath.Join(util.DataDir, boxID, ".siyuan")
	if _, ok := w.watchedDirs[dir]; ok {
		return
	}
	if !gulu.File.IsDir(dir) {
		return
	}
	if err := w.notifier.add(dir); nil != err {
		logging.LogWarnf("watch notebook config [%s] failed, fall back to periodic scanning: %s", dir, err)
		w.polling = true
		return
	}
	w.watchedDirs[dir] = struct{}{}
}

// rebuildWatches 在事件溢出或大量目录变化后重建监听。
func (w *dataWatcher) rebuildWatches() {
	if nil == w.notifier || w.polling {
		return
	}
	for dir := range w.watchedDirs {
		if dir == util.DataDir {
			continue
		}
		_ = w.notifier.remove(dir)
		delete(w.watchedDirs, dir)
	}
	for _, boxID := range w.openBoxIDs() {
		w.ensureBoxWatches(boxID)
	}
}

func filterRemovedDataFiles(keys []string) (ret []string) {
	for _, key := range keys {
		boxID, rel, ok := parseDataWatchKey(key)
		if !ok {
			continue
		}
		absPath := filepath.Join(util.DataDir, filepath.FromSlash(key))
		if _, err := os.Stat(absPath); nil == err {
			continue
		}
		rootID := util.GetTreeID(rel)
		bt := treenode.GetBlockTreeInExactBox(rootID, boxID)
		if nil == bt || bt.BoxID != boxID || bt.Path != rel {
			// 索引中已不存在或已指向其他笔记本或新路径，无需重复移除。
			continue
		}
		ret = append(ret, "/"+key)
	}
	sort.Strings(ret)
	return
}

// listBoxDocumentStamps 返回笔记本内文档源相对路径到元数据的映射，路径以 / 开头。
func listBoxDocumentStamps(boxDir string) (ret map[string]util.DataFileStamp, err error) {
	return listDocumentStampsInDir(boxDir, boxDir)
}

// listDocumentStampsInDir 返回 dir 子树内文档源相对于 boxDir 的路径和元数据。
func listDocumentStampsInDir(dir, boxDir string) (ret map[string]util.DataFileStamp, err error) {
	ret = map[string]util.DataFileStamp{}
	err = filepath.WalkDir(dir, func(absPath string, entry fs.DirEntry, walkErr error) error {
		if nil != walkErr {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			if absPath != dir && util.IsReservedFilename(entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".sy") ||
			!ast.IsNodeIDPattern(strings.TrimSuffix(entry.Name(), ".sy")) {
			return nil
		}
		info, infoErr := entry.Info()
		if nil != infoErr {
			// 目录枚举后条目可能被并发移动或删除。
			return nil
		}
		rel, relErr := filepath.Rel(boxDir, absPath)
		if nil != relErr {
			return nil
		}
		ret["/"+filepath.ToSlash(rel)] = util.DataFileStampOf(info)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return
}

func diffDataWatchSnapshot(prev, current map[string]util.DataFileStamp, missingSince map[string]time.Time, now time.Time, removeGrace time.Duration) (changed, removed []string) {
	for key, stamp := range current {
		old, ok := prev[key]
		if !ok || old != stamp {
			changed = append(changed, key)
		}
		delete(missingSince, key)
	}
	for key := range prev {
		if _, ok := current[key]; ok {
			continue
		}
		since, ok := missingSince[key]
		if !ok {
			missingSince[key] = now
			continue
		}
		if now.Sub(since) >= removeGrace {
			removed = append(removed, key)
			delete(missingSince, key)
		}
	}
	sort.Strings(changed)
	sort.Strings(removed)
	return
}

func parseDataWatchKey(key string) (boxID, rel string, ok bool) {
	key = strings.TrimPrefix(filepath.ToSlash(key), "/")
	boxID, relSlash, found := strings.Cut(key, "/")
	if !found || !ast.IsNodeIDPattern(boxID) || "" == relSlash {
		return "", "", false
	}
	if !strings.HasSuffix(relSlash, ".sy") || strings.ContainsAny(relSlash, "\\\x00") {
		return "", "", false
	}
	rel = "/" + relSlash
	if path.Clean(rel) != rel {
		return "", "", false
	}
	return boxID, rel, true
}

// dataWatchKeyOfAbsPath 把文件系统路径转换为快照键。
func dataWatchKeyOfAbsPath(absPath string) (key string, ok bool) {
	rel, err := filepath.Rel(util.DataDir, filepath.Clean(absPath))
	if nil != err {
		return "", false
	}
	key = filepath.ToSlash(rel)
	_, _, ok = parseDataWatchKey(key)
	return
}

// dataWatchKeyOfIndexPath 把 /box/path.sy 形式的索引路径转换为快照键。
func dataWatchKeyOfIndexPath(indexPath string) (key string, ok bool) {
	key = strings.TrimPrefix(filepath.ToSlash(indexPath), "/")
	_, _, ok = parseDataWatchKey(key)
	return
}

func dataWatchAbsPath(key string) string {
	return filepath.Join(util.DataDir, filepath.FromSlash(key))
}

func (w *dataWatcher) loadState() {
	statePath := filepath.Join(util.ConfDir, "data-watch.json")
	info, err := os.Stat(statePath)
	if nil != err {
		return
	}
	if info.Size() > dataWatchStateLimit {
		logging.LogWarnf("data watch state [%s] is too large, ignore it", statePath)
		return
	}
	data, err := os.ReadFile(statePath)
	if nil != err {
		logging.LogWarnf("read data watch state [%s] failed: %s", statePath, err)
		return
	}
	var state dataWatchState
	if err = json.Unmarshal(data, &state); nil != err {
		logging.LogWarnf("parse data watch state [%s] failed: %s", statePath, err)
		return
	}
	if dataWatchStateVersion != state.Version {
		return
	}
	if 0 == len(state.Files) && 0 == len(state.Boxes) {
		return
	}
	for key, stamp := range state.Files {
		if _, _, ok := parseDataWatchKey(key); ok {
			w.stamps[key] = stamp
		}
	}
	for boxID, closed := range state.Boxes {
		if ast.IsNodeIDPattern(boxID) {
			w.boxes[boxID] = closed
		}
	}
	for key := range w.stamps {
		if boxID, _, ok := parseDataWatchKey(key); ok {
			if _, exists := w.boxes[boxID]; !exists {
				w.boxes[boxID] = false
			}
		}
	}
	w.stateLoaded = true
}

func (w *dataWatcher) saveState(force bool) {
	if !force && time.Since(w.lastStateSaved) < dataWatchStateSaveInterval {
		return
	}
	if "" == util.ConfDir {
		return
	}

	state := dataWatchState{Version: dataWatchStateVersion, Boxes: w.boxes, Files: w.stamps}
	data, err := json.Marshal(state)
	if nil != err {
		logging.LogWarnf("marshal data watch state failed: %s", err)
		return
	}
	statePath := filepath.Join(util.ConfDir, "data-watch.json")
	if err = os.MkdirAll(util.ConfDir, 0755); nil != err {
		logging.LogWarnf("create data watch state directory failed: %s", err)
		return
	}
	if err = gulu.File.WriteFileSafer(statePath, data, 0600); nil != err {
		logging.LogWarnf("write data watch state [%s] failed: %s", statePath, err)
		return
	}
	w.lastStateSaved = time.Now()
	w.dirty = false
}
