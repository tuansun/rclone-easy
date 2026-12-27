package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rclone-easy/internal/model"
)

func TestStoreInitAndReloadUTF8(t *testing.T) {
	dir := t.TempDir()
	path, err := ResolveDataFilePath(dir)
	if err != nil {
		t.Fatalf("ResolveDataFilePath failed: %v", err)
	}
	if filepath.Base(path) != DataFileName {
		t.Fatalf("unexpected filename: %s", path)
	}

	s, err := New(path)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	// File phải được tạo ngay lần chạy đầu.
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected data file to exist: %v", err)
	}

	// Lưu SyncGroup có tiếng Việt.
	grp, err := s.SaveSyncGroup(model.SyncGroup{
		Name:            "Sao lưu máy tính cá nhân",
		Description:     "Đồng bộ tài liệu & ảnh vào thư mục mã hóa",
		Mode:            "sync",
		Remote:          "gdrive-crypt:",
		BasePath:        "PC_Backup",
		GuardEmptyLocal: true,
		BackupDeleted:   true,
		FastList:        true,
		Folders: []model.FolderMapping{
			{LocalPath: `D:\Tài liệu`, RemoteSubpath: "TaiLieu", Enabled: true, Note: "Hợp đồng"},
		},
	})
	if err != nil {
		t.Fatalf("SaveSyncGroup failed: %v", err)
	}
	if grp.ID == "" || grp.Folders[0].ID == "" {
		t.Fatalf("expected auto-assigned IDs, got %+v", grp)
	}

	// Lưu không escape ký tự Unicode/HTML.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read raw json failed: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "Sao lưu máy tính cá nhân") || !strings.Contains(text, "tài liệu & ảnh") {
		t.Fatalf("expected raw UTF-8 Vietnamese without HTML escaping, got: %s", text)
	}

	// Nạp lại từ đĩa.
	s2, err := New(path)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	got, ok := s2.GetSyncGroup("sao lưu máy tính cá nhân")
	if !ok {
		t.Fatalf("expected GetSyncGroup case-insensitive match")
	}
	if got.ID != grp.ID || len(got.Folders) != 1 || got.Folders[0].LocalPath != `D:\Tài liệu` {
		t.Fatalf("unexpected reloaded group: %+v", got)
	}

	if err := s2.TouchSyncGroupRun(grp.ID); err != nil {
		t.Fatalf("TouchSyncGroupRun failed: %v", err)
	}
	got, _ = s2.GetSyncGroup(grp.ID)
	if got.RunCount != 1 || got.LastRunAt == "" {
		t.Fatalf("expected RunCount=1, got %+v", got)
	}
}

func TestStorePresetsAndHistoryLimits(t *testing.T) {
	dir := t.TempDir()
	s, err := New(filepath.Join(dir, DataFileName))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	st := s.GetSettings()
	st.MaxHistory = 3
	if err := s.UpdateSettings(st); err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}

	p, err := s.SavePreset(model.Preset{
		Name:   "Kiểm tra dung lượng Drive",
		Pinned: true,
		Config: model.JobConfig{
			Action: "about",
			Source: model.Endpoint{Type: "remote", Remote: "gdrive-crypt:"},
		},
	})
	if err != nil {
		t.Fatalf("SavePreset failed: %v", err)
	}
	p.Name = "Dung lượng Drive mã hóa"
	p2, err := s.SavePreset(p)
	if err != nil {
		t.Fatalf("update preset failed: %v", err)
	}
	if p2.ID != p.ID || p2.Name != "Dung lượng Drive mã hóa" {
		t.Fatalf("unexpected updated preset: %+v", p2)
	}

	// Thêm 5 lịch sử, chỉ giữ 3 cái mới nhất.
	longLog := strings.Repeat("dòng log kiểm tra tiếng Việt 1234567890\n", 1000)
	for i := 1; i <= 5; i++ {
		if err := s.AddHistory(model.HistoryEntry{
			ID:      fmt.Sprintf("his_%d", i),
			Kind:    "single",
			Status:  "success",
			LogTail: longLog,
			Items: []model.HistoryItemResult{
				{FolderID: "f1", LogTail: longLog},
			},
		}); err != nil {
			t.Fatalf("AddHistory %d failed: %v", i, err)
		}
	}
	hist := s.ListHistory()
	if len(hist) != 3 {
		t.Fatalf("expected 3 history entries, got %d", len(hist))
	}
	if hist[0].ID != "his_5" || hist[2].ID != "his_3" {
		t.Fatalf("unexpected history order: %s, %s, %s", hist[0].ID, hist[1].ID, hist[2].ID)
	}
	if len(hist[0].LogTail) > maxSingleLogBytes+100 {
		t.Fatalf("expected truncated LogTail, got %d bytes", len(hist[0].LogTail))
	}
	if len(hist[0].Items[0].LogTail) > maxItemLogBytes+100 {
		t.Fatalf("expected truncated item LogTail, got %d bytes", len(hist[0].Items[0].LogTail))
	}

	if err := s.DeleteHistory("his_4"); err != nil {
		t.Fatalf("DeleteHistory failed: %v", err)
	}
	if len(s.ListHistory()) != 2 {
		t.Fatalf("expected 2 history entries after delete")
	}
	if err := s.ClearHistory(); err != nil {
		t.Fatalf("ClearHistory failed: %v", err)
	}
	if len(s.ListHistory()) != 0 {
		t.Fatalf("expected 0 history entries after clear")
	}
	if err := s.DeletePreset(p.ID); err != nil {
		t.Fatalf("DeletePreset failed: %v", err)
	}
	if len(s.ListPresets()) != 0 {
		t.Fatalf("expected 0 presets after delete")
	}
}
