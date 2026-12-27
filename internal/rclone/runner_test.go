package rclone

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rclone-easy/internal/model"
	"rclone-easy/internal/store"
)

func writeFakeRclone(t *testing.T, dir string) string {
	t.Helper()
	script := `#!/usr/bin/env bash
set -e
cmd="$1"
shift || true
case "$cmd" in
  version)
    echo "rclone v1.68.2"
    ;;
  listremotes)
    if [[ "$1" == "--long" ]]; then
      echo "gdrive:        drive"
      echo "gdrive-crypt:  crypt"
    else
      echo "gdrive:"
      echo "gdrive-crypt:"
    fi
    ;;
  lsf)
    echo "PC_Backup/"
    echo "Archive/"
    ;;
  config)
    if [[ "$1" == "create" ]]; then
      echo "Created remote $2"
      exit 0
    fi
    ;;
  copy|sync|bisync)
    src="$1"
    dst="$2"
    if [[ "$*" == *"FAIL_THIS"* || "$src" == *"fail_dir"* ]]; then
      echo "ERROR : simulated failure on $src" >&2
      exit 3
    fi
    if [[ "$src" == *"slow_dir"* ]]; then
      echo "10 MiB / 100 MiB, 10%, 5 MiB/s, ETA 18s"
      sleep 2
    fi
    echo "12.5 MiB / 25 MiB, 50%, 6.2 MiB/s, ETA 2s"
    echo "INFO  : Copied file.txt -> $dst"
    echo "25 MiB / 25 MiB, 100%, 10 MiB/s, ETA 0s"
    exit 0
    ;;
  *)
    echo "unknown cmd $cmd" >&2
    exit 2
    ;;
esac
`
	p := filepath.Join(dir, "rclone")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake rclone: %v", err)
	}
	return p
}

func waitJobEnd(t *testing.T, ch <-chan Event, timeout time.Duration) model.HistoryEntry {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev := <-ch:
			if ev.Type == "job_end" {
				return ev.Data.(model.HistoryEntry)
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for job_end")
		}
	}
}

func TestDiscoverListAndCreateCrypt(t *testing.T) {
	dir := t.TempDir()
	fake := writeFakeRclone(t, dir)

	resolved, ver, found := DiscoverRclone(fake, dir)
	if !found || resolved != fake || !strings.Contains(ver, "rclone v1.68.2") {
		t.Fatalf("unexpected discover result: %q %q %v", resolved, ver, found)
	}

	remotes, err := ListRemotes(context.Background(), fake)
	if err != nil {
		t.Fatalf("ListRemotes failed: %v", err)
	}
	if len(remotes) != 2 || !remotes[0].IsCrypt || remotes[0].Name != "gdrive-crypt:" {
		t.Fatalf("expected crypt remote sorted first, got %+v", remotes)
	}

	dirs, err := ListRemoteDirs(context.Background(), fake, "gdrive-crypt:", "")
	if err != nil {
		t.Fatalf("ListRemoteDirs failed: %v", err)
	}
	if len(dirs) != 2 || dirs[0] != "Archive" || dirs[1] != "PC_Backup" {
		t.Fatalf("unexpected dirs: %+v", dirs)
	}

	if err := CreateCryptRemote(context.Background(), fake, CreateCryptRequest{
		CryptName:          "my-crypt",
		BaseRemote:         "gdrive:",
		FolderName:         "VaultEncrypted",
		Password:           "super-secret-pass",
		FilenameEncryption: "standard",
		DirNameEncryption:  true,
	}); err != nil {
		t.Fatalf("CreateCryptRemote failed: %v", err)
	}

	if err := CreateCryptRemote(context.Background(), fake, CreateCryptRequest{
		CryptName:  "gdrive",
		BaseRemote: "gdrive:",
		FolderName: "Vault",
		Password:   "pw",
	}); err == nil {
		t.Fatalf("expected error when crypt name equals base remote")
	}
}

func TestParseProgressLine(t *testing.T) {
	p, ok := ParseProgressLine("12.3 MiB / 50 MiB, 25%, 4.1 MiB/s, ETA 9s")
	if !ok || !p.HasPercent || p.Percent != 25 || p.Speed != "4.1 MiB/s" || p.ETA != "9s" {
		t.Fatalf("unexpected progress parse: %+v ok=%v", p, ok)
	}
	p2, ok := ParseProgressLine("2026/12/27 08:00:01 INFO  : Transferred: 5 MiB / 10 MiB, 50%, 1 MiB/s, ETA 5s")
	if !ok || p2.Percent != 50 {
		t.Fatalf("unexpected prefixed progress parse: %+v ok=%v", p2, ok)
	}
}

func TestManagerGroupGuardsPartialRetryAndStop(t *testing.T) {
	dir := t.TempDir()
	fake := writeFakeRclone(t, dir)
	st, err := store.New(filepath.Join(dir, store.DataFileName))
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	mgr := NewManager(st)
	ch, unsub := mgr.Subscribe()
	defer unsub()

	docsDir := filepath.Join(dir, "docs")
	emptyDir := filepath.Join(dir, "empty")
	missingDir := filepath.Join(dir, "missing")
	failDir := filepath.Join(dir, "fail_dir")
	slowDir := filepath.Join(dir, "slow_dir")
	_ = os.MkdirAll(docsDir, 0o755)
	_ = os.WriteFile(filepath.Join(docsDir, "a.txt"), []byte("hello"), 0o644)
	_ = os.MkdirAll(emptyDir, 0o755)
	_ = os.MkdirAll(failDir, 0o755)
	_ = os.WriteFile(filepath.Join(failDir, "b.txt"), []byte("hello"), 0o644)
	_ = os.MkdirAll(slowDir, 0o755)
	_ = os.WriteFile(filepath.Join(slowDir, "c.txt"), []byte("hello"), 0o644)

	// 1. Batch có 1 thành công, 1 bị chặn do rỗng, 1 thiếu thư mục, 1 lỗi rclone -> status "partial".
	grp, err := st.SaveSyncGroup(model.SyncGroup{
		Name:            "Test Batch",
		Mode:            "sync",
		Remote:          "gdrive-crypt:",
		BasePath:        "PC_Backup",
		GuardEmptyLocal: true,
		BackupDeleted:   true,
		FastList:        true,
		Folders: []model.FolderMapping{
			{ID: "f_ok", LocalPath: docsDir, RemoteSubpath: "Docs", Enabled: true},
			{ID: "f_empty", LocalPath: emptyDir, RemoteSubpath: "Empty", Enabled: true},
			{ID: "f_miss", LocalPath: missingDir, RemoteSubpath: "Miss", Enabled: true},
			{ID: "f_fail", LocalPath: failDir, RemoteSubpath: "Fail", Enabled: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveSyncGroup failed: %v", err)
	}

	if _, err := mgr.StartGroup(fake, grp, nil, true); err != nil {
		t.Fatalf("StartGroup failed: %v", err)
	}
	res := waitJobEnd(t, ch, 10*time.Second)
	if res.Status != "partial" || res.SuccessCount != 1 || res.FailedCount != 3 {
		t.Fatalf("unexpected batch result: status=%s ok=%d fail=%d", res.Status, res.SuccessCount, res.FailedCount)
	}
	if !strings.Contains(res.Items[1].ErrorSummary, "rỗng") {
		t.Fatalf("expected empty guard error, got: %s", res.Items[1].ErrorSummary)
	}
	if !strings.Contains(res.Items[2].ErrorSummary, "không tồn tại") {
		t.Fatalf("expected missing dir error, got: %s", res.Items[2].ErrorSummary)
	}

	// 2. Retry riêng 1 thư mục tốt.
	if _, err := mgr.StartGroup(fake, grp, []string{"f_ok"}, false); err != nil {
		t.Fatalf("StartGroup retry failed: %v", err)
	}
	res2 := waitJobEnd(t, ch, 10*time.Second)
	if res2.Status != "success" || res2.TotalCount != 1 {
		t.Fatalf("expected retry success, got %+v", res2)
	}

	// 3. Hủy giữa chừng.
	slowGrp := model.SyncGroup{
		Name:   "Slow Batch",
		Mode:   "copy",
		Remote: "gdrive-crypt:",
		Folders: []model.FolderMapping{
			{ID: "fs1", LocalPath: slowDir, RemoteSubpath: "Slow", Enabled: true},
			{ID: "fs2", LocalPath: docsDir, RemoteSubpath: "Docs", Enabled: true},
		},
	}
	if _, err := mgr.StartGroup(fake, slowGrp, nil, false); err != nil {
		t.Fatalf("StartGroup slow failed: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := mgr.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	res3 := waitJobEnd(t, ch, 10*time.Second)
	if res3.Status != "cancelled" {
		t.Fatalf("expected cancelled status, got %s", res3.Status)
	}
}
