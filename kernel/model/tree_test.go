// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/88250/lute/parse"
)

func TestLoadTreeByBlockTreeMissing(t *testing.T) {
	tree, err := loadTreeByBlockTree(nil)
	if tree != nil || !errors.Is(err, ErrTreeNotFound) {
		t.Fatalf("missing block tree returned %v, %v", tree, err)
	}
}

func TestLoadTreeRetriesTransientMissingFileDuringDataWatch(t *testing.T) {
	oldActivity := dataWatchLastEventUnixNano.Swap(time.Now().UnixNano())
	t.Cleanup(func() { dataWatchLastEventUnixNano.Store(oldActivity) })

	want := &parse.Tree{}
	attempts := 0
	ret, needFix, err := loadTreeWithTransientDataWatchRetry(func() (*parse.Tree, bool, error) {
		attempts++
		if attempts < 3 {
			return nil, false, &os.PathError{Op: "open", Path: "note.sy", Err: os.ErrNotExist}
		}
		return want, true, nil
	})
	if err != nil || ret != want || !needFix || attempts != 3 {
		t.Fatalf("transient missing file was not retried: ret=%v needFix=%v attempts=%d err=%v", ret, needFix, attempts, err)
	}

	dataWatchLastEventUnixNano.Store(0)
	attempts = 0
	_, _, err = loadTreeWithTransientDataWatchRetry(func() (*parse.Tree, bool, error) {
		attempts++
		return nil, false, &os.PathError{Op: "open", Path: "note.sy", Err: os.ErrNotExist}
	})
	if !errors.Is(err, os.ErrNotExist) || attempts != 1 {
		t.Fatalf("inactive watcher must not retry: attempts=%d err=%v", attempts, err)
	}
}
