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
    echo "rclone v1.76.1"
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
    target="${@: -1}"
    if [[ "$target" == *"NotExist"* ]]; then
      echo "ERROR : error listing: directory not found" >&2
      exit 3
    fi
    if [[ "$target" == *"EmptyRoot:"* ]]; then
      echo "ERROR : error listing: directory not found" >&2
      exit 3
    fi
    if [[ "$target" == *"PartialCrypt:"* ]]; then
      echo "Project/"
      echo "NOTICE: skipping undecryptable file" >&2
      exit 1
    fi
    echo "PC_Backup/"
    echo "Archive/"
    ;;
  mkdir)
    exit 0
    ;;
  config)
    if [[ "$1" == "create" ]]; then
      if [[ "$2" == "failsecret" ]]; then
        echo "ERROR : invalid config $* " >&2
        exit 1
      fi
      echo "Created remote $2 ($3)"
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
    if [[ "$src" == *"burst_dir"* ]]; then
      for i in $(seq 1 500); do
        echo "INFO  : file_$i.txt: Copied (new)"
      done
      echo "100 MiB / 100 MiB, 100%, 50 MiB/s, ETA 0s"
      exit 0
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

func waitJobEnd(t *testing.T, ch <-chan Event, timeout time.Duration) (model.HistoryEntry, int) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	logLines := 0
	for {
		select {
		case ev := <-ch:
			if ev.Type == "job_logs" {
				if m, ok := ev.Data.(map[string]any); ok {
					if lines, ok := m["lines"].([]string); ok {
						logLines += len(lines)
					}
				}
			}
			if ev.Type == "job_end" {
				return ev.Data.(model.HistoryEntry), logLines
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for job_end")
		}
	}
}

func TestDiscoverListBrowseAndCreateRemotes(t *testing.T) {
	dir := t.TempDir()
	fake := writeFakeRclone(t, dir)

	resolved, ver, found := DiscoverRclone(fake, dir)
	if !found || resolved != fake || !strings.Contains(ver, "rclone v1.76.1") {
		t.Fatalf("unexpected discover result: %q %q %v", resolved, ver, found)
	}

	remotes, err := ListRemotes(context.Background(), fake)
	if err != nil {
		t.Fatalf("ListRemotes failed: %v", err)
	}
	if len(remotes) != 2 || !remotes[0].IsCrypt || remotes[0].Name != "gdrive-crypt:" {
		t.Fatalf("expected crypt remote sorted first, got %+v", remotes)
	}

	// Thư mục tồn tại bình thường.
	res, err := ListRemoteDirs(context.Background(), fake, "gdrive-crypt:", "")
	if err != nil {
		t.Fatalf("ListRemoteDirs failed: %v", err)
	}
	if len(res.Dirs) != 2 || res.Dirs[0] != "Archive" || res.Dirs[1] != "PC_Backup" {
		t.Fatalf("unexpected dirs: %+v", res)
	}

	// Subpath chưa tồn tại -> fallback về root kèm notice (không lỗi).
	res2, err := ListRemoteDirs(context.Background(), fake, "gdrive-crypt:", "NotExist")
	if err != nil {
		t.Fatalf("expected graceful fallback on missing subpath, got err: %v", err)
	}
	if res2.Path != "" || len(res2.Dirs) != 2 || !strings.Contains(res2.Notice, "chưa có trên Cloud") {
		t.Fatalf("unexpected fallback result: %+v", res2)
	}

	// Kho rỗng ở root (exit 3 directory not found) -> danh sách rỗng + notice.
	res3, err := ListRemoteDirs(context.Background(), fake, "EmptyRoot:", "")
	if err != nil {
		t.Fatalf("expected graceful empty root result, got err: %v", err)
	}
	if len(res3.Dirs) != 0 || res3.Notice == "" {
		t.Fatalf("unexpected empty root result: %+v", res3)
	}

	// Kết quả từng phần (cảnh báo stderr nhưng stdout vẫn có thư mục).
	res4, err := ListRemoteDirs(context.Background(), fake, "PartialCrypt:", "")
	if err != nil || len(res4.Dirs) != 1 || res4.Dirs[0] != "Project" {
		t.Fatalf("expected partial crypt dirs, got %+v err=%v", res4, err)
	}

	// Tạo thư mục trên Cloud.
	if err := MakeRemoteDir(context.Background(), fake, "gdrive-crypt:", "PC_Backup/New"); err != nil {
		t.Fatalf("MakeRemoteDir failed: %v", err)
	}

	// Kết nối Google Drive 1-click (mặc định).
	created, err := ConnectGoogleDrive(context.Background(), fake, ConnectGDriveRequest{Name: "mygdrive"})
	if err != nil || created != "mygdrive:" {
		t.Fatalf("ConnectGoogleDrive default failed: %q %v", created, err)
	}

	// Kết nối Google Drive với Client ID & Secret riêng.
	created2, err := ConnectGoogleDrive(context.Background(), fake, ConnectGDriveRequest{
		Name:         "mygdrive2",
		ClientID:     "12345.apps.googleusercontent.com",
		ClientSecret: "GOCSPX-my-secret-value",
	})
	if err != nil || created2 != "mygdrive2:" {
		t.Fatalf("ConnectGoogleDrive custom failed: %q %v", created2, err)
	}

	// Nhập thiếu Client Secret -> báo lỗi kiểm tra.
	if _, err := ConnectGoogleDrive(context.Background(), fake, ConnectGDriveRequest{
		Name:     "partial",
		ClientID: "12345.apps.googleusercontent.com",
	}); err == nil {
		t.Fatalf("expected error when only client_id is provided")
	}

	// Lỗi từ rclone có chứa secret -> phải được che thành ***.
	_, err = ConnectGoogleDrive(context.Background(), fake, ConnectGDriveRequest{
		Name:         "failsecret",
		ClientID:     "12345.apps.googleusercontent.com",
		ClientSecret: "GOCSPX-ultra-secret",
	})
	if err == nil || strings.Contains(err.Error(), "GOCSPX-ultra-secret") || !strings.Contains(err.Error(), "***") {
		t.Fatalf("expected scrubbed secret in error, got: %v", err)
	}

	// Tạo remote crypt (kèm best-effort mkdir).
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

func TestManagerGroupGuardsPartialRetryBurstAndStop(t *testing.T) {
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
	burstDir := filepath.Join(dir, "burst_dir")
	for _, d := range []string{docsDir, emptyDir, failDir, slowDir, burstDir} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(docsDir, "a.txt"), []byte("hello"), 0o644)
	_ = os.WriteFile(filepath.Join(failDir, "b.txt"), []byte("hello"), 0o644)
	_ = os.WriteFile(filepath.Join(slowDir, "c.txt"), []byte("hello"), 0o644)
	_ = os.WriteFile(filepath.Join(burstDir, "d.txt"), []byte("hello"), 0o644)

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
	res, _ := waitJobEnd(t, ch, 10*time.Second)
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
	res2, _ := waitJobEnd(t, ch, 10*time.Second)
	if res2.Status != "success" || res2.TotalCount != 1 {
		t.Fatalf("expected retry success, got %+v", res2)
	}

	// 3. Burst 500 dòng log liên tiếp (kiểm tra batching job_logs & cap 300 dòng live).
	burstGrp := model.SyncGroup{
		Name:   "Burst Test",
		Mode:   "copy",
		Remote: "gdrive-crypt:",
		Folders: []model.FolderMapping{
			{ID: "fb1", LocalPath: burstDir, RemoteSubpath: "Burst", Enabled: true},
		},
	}
	if _, err := mgr.StartGroup(fake, burstGrp, nil, false); err != nil {
		t.Fatalf("StartGroup burst failed: %v", err)
	}
	resBurst, batchedLines := waitJobEnd(t, ch, 10*time.Second)
	if resBurst.Status != "success" || batchedLines < 450 {
		t.Fatalf("expected burst success with batched job_logs >=450, got status=%s lines=%d", resBurst.Status, batchedLines)
	}
	if len(mgr.State().Logs) > maxLiveLogLines {
		t.Fatalf("expected live logs capped at %d, got %d", maxLiveLogLines, len(mgr.State().Logs))
	}

	// 4. Hủy giữa chừng.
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
	res3, _ := waitJobEnd(t, ch, 10*time.Second)
	if res3.Status != "cancelled" {
		t.Fatalf("expected cancelled status, got %s", res3.Status)
	}
}
