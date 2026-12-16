// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build fts5 && !darwin

package model

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/siyuan-note/siyuan/kernel/sql"
	"github.com/siyuan-note/siyuan/kernel/treenode"
	"github.com/siyuan-note/siyuan/kernel/util"
)

func setupDataWatcherBoxTest(t *testing.T) *fileOperationTestFixture {
	t.Helper()
	fixture := setupFileOperationTest(t)
	originalTempDir, originalQueueDir := util.TempDir, util.QueueDir
	originalDBPath, originalHistoryDBPath, originalAssetContentDBPath := util.DBPath, util.HistoryDBPath, util.AssetContentDBPath
	t.Cleanup(func() {
		util.TempDir, util.QueueDir = originalTempDir, originalQueueDir
		util.DBPath, util.HistoryDBPath, util.AssetContentDBPath = originalDBPath, originalHistoryDBPath, originalAssetContentDBPath
	})
	util.TempDir = t.TempDir()
	util.QueueDir = filepath.Join(util.TempDir, "queue")
	util.DBPath = filepath.Join(util.TempDir, "siyuan.db")
	util.HistoryDBPath = filepath.Join(util.TempDir, "history.db")
	util.AssetContentDBPath = filepath.Join(util.TempDir, "asset_content.db")
	sql.InitDatabase(true)
	sql.InitHistoryDatabase(true)
	sql.InitAssetContentDatabase(true)
	t.Cleanup(sql.CloseDatabase)
	return fixture
}

func newDataWatcherBoxTestWatcher(boxID string, closed bool) *dataWatcher {
	return &dataWatcher{
		boxes:             map[string]bool{boxID: closed},
		presentBoxes:      map[string]bool{},
		boxesMissingSince: map[string]time.Time{},
		seedBoxes:         map[string]bool{},
		stamps:            map[string]util.DataFileStamp{},
		missingSince:      map[string]time.Time{},
		retryAt:           map[string]time.Time{},
		retryCount:        map[string]int{},
		watchedDirs:       map[string]struct{}{},
		initialized:       true,
	}
}

func TestScanBoxesRechecksExpiredMissingNotebook(t *testing.T) {
	fixture := setupDataWatcherBoxTest(t)
	missingBoxID := "20260718000003-abcdefg"
	docID := "20260718000004-abcdefg"
	tree := treenode.NewTree(missingBoxID, "/"+docID+".sy", "/Missing", "Missing")
	treenode.UpsertBlockTree(tree)

	watcher := newDataWatcherBoxTestWatcher(fixture.box.ID, false)
	watcher.boxes[missingBoxID] = false
	now := time.Now()

	// 宽限期内保留待确认状态和索引。
	watcher.boxesMissingSince[missingBoxID] = now
	if watcher.scanBoxes() {
		t.Fatal("missing notebook inside grace must not change")
	}
	if _, ok := watcher.boxes[missingBoxID]; !ok {
		t.Fatal("missing notebook must be kept inside grace")
	}
	if _, ok := watcher.boxesMissingSince[missingBoxID]; !ok {
		t.Fatal("missing notebook state must be kept inside grace")
	}
	if nil == treenode.GetBlockTreeInExactBox(docID, missingBoxID) {
		t.Fatal("missing notebook index must be kept inside grace")
	}

	// 宽限期到期后复查必须清理索引并移除笔记本。
	watcher.boxesMissingSince[missingBoxID] = now.Add(-dataWatchBoxRemoveGrace - time.Second)
	if !watcher.scanBoxes() {
		t.Fatal("expired missing notebook must trigger cleanup")
	}
	if _, ok := watcher.boxes[missingBoxID]; ok {
		t.Fatal("expired missing notebook must be removed")
	}
	if nil != treenode.GetBlockTreeInExactBox(docID, missingBoxID) {
		t.Fatal("expired missing notebook index must be removed")
	}
}

func TestScanBoxesHandlesExternalNotebookClose(t *testing.T) {
	fixture := setupDataWatcherBoxTest(t)
	boxID := fixture.box.ID
	docID := "20260718000004-abcdefg"
	docPath := "/" + docID + ".sy"
	tree := treenode.NewTree(boxID, docPath, "/Doc", "Doc")
	treenode.UpsertBlockTree(tree)
	box := &Box{ID: boxID}
	watcher := newDataWatcherBoxTestWatcher(boxID, false)
	watcher.notifier = newDataWatchTestNotifier(1)
	watcher.stamps[boxID+docPath] = util.DataFileStamp{Size: 1, ModTime: 1}
	if nil == treenode.GetBlockTreeInExactBox(docID, boxID) {
		t.Fatal("fixture index must exist before close")
	}

	boxConf := box.GetConf()
	boxConf.Closed = true
	if err := box.SaveConf(boxConf); err != nil {
		t.Fatal(err)
	}
	if !watcher.scanBoxes() {
		t.Fatal("external notebook close must be detected")
	}
	if closed, ok := watcher.boxes[boxID]; !ok || !closed {
		t.Fatalf("notebook must be marked closed: %#v", watcher.boxes)
	}
	if nil != treenode.GetBlockTreeInExactBox(docID, boxID) {
		t.Fatal("closed notebook index must be cleared")
	}
	if _, ok := watcher.stamps[boxID+docPath]; ok {
		t.Fatal("closed notebook baseline must be cleared")
	}
	confDir := filepath.Join(util.DataDir, boxID, ".siyuan")
	if _, ok := watcher.watchedDirs[confDir]; !ok {
		t.Fatalf("closed notebook conf dir must stay watched: %#v", watcher.watchedDirs)
	}
}

func TestScanBoxesHandlesExternalNotebookOpen(t *testing.T) {
	fixture := setupDataWatcherBoxTest(t)
	boxID := fixture.box.ID
	docID := "20260718000004-abcdefg"
	docPath := "/" + docID + ".sy"
	tree := treenode.NewTree(boxID, docPath, "/Doc", "Doc")
	treenode.UpsertBlockTree(tree)
	watcher := newDataWatcherBoxTestWatcher(boxID, true)
	if nil == treenode.GetBlockTreeInExactBox(docID, boxID) {
		t.Fatal("fixture index must exist before open")
	}

	if !watcher.scanBoxes() {
		t.Fatal("external notebook open must be detected")
	}
	if closed, ok := watcher.boxes[boxID]; !ok || closed {
		t.Fatalf("notebook must be marked open: %#v", watcher.boxes)
	}
	if !watcher.seedBoxes[boxID] {
		t.Fatal("reopened notebook must seed its baseline")
	}
	if nil == treenode.GetBlockTreeInExactBox(docID, boxID) {
		t.Fatal("existing notebook index must be kept on open")
	}
}

func TestFilterRemovedDataFilesKeepsCrossNotebookMovedDocument(t *testing.T) {
	fixture := setupDataWatcherBoxTest(t)
	boxA := fixture.box.ID
	boxB := "20260718000003-abcdefg"
	docID := "20260718000004-abcdefg"
	docPath := "/" + docID + ".sy"

	// 文档已从 boxA 移到 boxB 且目标位置完成索引。
	tree := treenode.NewTree(boxB, docPath, "/Moved", "Moved")
	treenode.UpsertBlockTree(tree)

	oldKey := boxA + docPath
	if got := filterRemovedDataFiles([]string{"/" + oldKey}); 0 != len(got) {
		t.Fatalf("cross notebook move must not be removed: %#v", got)
	}
	if got := removeIndexesWithoutStatusAtPath([]string{"/" + oldKey}); 0 != len(got) {
		t.Fatalf("cross notebook move must not remove the target index: %#v", got)
	}
	if nil == treenode.GetBlockTreeInExactBox(docID, boxB) {
		t.Fatal("target notebook index must be kept")
	}

	// 目标笔记本自己的删除仍然生效。
	if got := removeIndexesWithoutStatusAtPath([]string{"/" + boxB + docPath}); !reflect.DeepEqual([]string{docID}, got) {
		t.Fatalf("removed root IDs mismatch: %#v", got)
	}
	if nil != treenode.GetBlockTreeInExactBox(docID, boxB) {
		t.Fatal("removed document index must be deleted")
	}
}
