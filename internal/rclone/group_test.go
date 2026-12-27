package rclone

import (
	"strings"
	"testing"

	"rclone-easy/internal/model"
)

func baseGroup() model.SyncGroup {
	return model.SyncGroup{
		ID:              "grp_1",
		Name:            "Backup PC",
		Mode:            "sync",
		Remote:          "gdrive-crypt:",
		BasePath:        "PC_Backup",
		GuardEmptyLocal: true,
		BackupDeleted:   true,
		FastList:        true,
		Transfers:       4,
		Checkers:        8,
		Folders: []model.FolderMapping{
			{ID: "f1", LocalPath: `D:\Documents`, RemoteSubpath: "Documents", Enabled: true},
			{ID: "f2", LocalPath: `D:\Photos`, RemoteSubpath: "Photos", Enabled: true},
			{ID: "f3", LocalPath: `D:\Ignored`, RemoteSubpath: "Ignored", Enabled: false},
		},
	}
}

func TestBuildGroupPlanSyncAndRestore(t *testing.T) {
	g := baseGroup()
	plan, err := BuildGroupPlan(g, nil, true, "20261227_080000")
	if err != nil {
		t.Fatalf("BuildGroupPlan failed: %v", err)
	}
	if len(plan) != 2 {
		t.Fatalf("expected 2 enabled jobs, got %d", len(plan))
	}
	if plan[0].RemoteTarget != "gdrive-crypt:PC_Backup/Documents" {
		t.Fatalf("unexpected remote target: %s", plan[0].RemoteTarget)
	}
	if plan[0].Config.BackupDir != "gdrive-crypt:PC_Backup/_Archive/20261227_080000/Documents" {
		t.Fatalf("unexpected backup-dir: %s", plan[0].Config.BackupDir)
	}
	if !strings.Contains(plan[0].CommandPreview, "--dry-run") || !strings.Contains(plan[0].CommandPreview, "--backup-dir") {
		t.Fatalf("unexpected preview: %s", plan[0].CommandPreview)
	}

	// Restore phải đảo chiều sang copy Cloud -> Local và không dùng --backup-dir.
	g.Mode = "restore"
	rplan, err := BuildGroupPlan(g, []string{"f2"}, false, "20261227_080000")
	if err != nil {
		t.Fatalf("restore BuildGroupPlan failed: %v", err)
	}
	if len(rplan) != 1 || rplan[0].Config.Action != "copy" {
		t.Fatalf("expected 1 copy restore job, got %+v", rplan)
	}
	if rplan[0].Config.Source.Type != "remote" || rplan[0].Config.Dest.Type != "local" || rplan[0].Config.BackupDir != "" {
		t.Fatalf("unexpected restore endpoints: %+v", rplan[0].Config)
	}
}

func TestValidateSyncGroupCollisions(t *testing.T) {
	// Trùng tên không phân biệt hoa thường.
	g := baseGroup()
	g.Folders[1].RemoteSubpath = "documents"
	if _, err := ValidateSyncGroup(g, nil); err == nil {
		t.Fatalf("expected duplicate subpath error")
	}

	// Lồng/đè thư mục cha-con.
	g = baseGroup()
	g.Folders[1].RemoteSubpath = "Documents/Photos"
	if _, err := ValidateSyncGroup(g, nil); err == nil {
		t.Fatalf("expected overlapping parent/child subpath error")
	}

	// Để trống subpath khi có >1 thư mục.
	g = baseGroup()
	g.Folders[1].RemoteSubpath = ""
	if _, err := ValidateSyncGroup(g, nil); err == nil {
		t.Fatalf("expected empty subpath rejection for multi-folder group")
	}

	// Trùng thư mục reserved _Archive khi BackupDeleted=true.
	g = baseGroup()
	g.Folders[1].RemoteSubpath = "_Archive/Old"
	if _, err := ValidateSyncGroup(g, nil); err == nil {
		t.Fatalf("expected _Archive reserved name error")
	}

	// Trùng thư mục local.
	g = baseGroup()
	g.Folders[1].LocalPath = `d:\documents\`
	if _, err := ValidateSyncGroup(g, nil); err == nil {
		t.Fatalf("expected duplicate local path error")
	}

	// Chặn path traversal "..".
	g = baseGroup()
	g.Folders[0].RemoteSubpath = "../escape"
	if _, err := ValidateSyncGroup(g, nil); err == nil {
		t.Fatalf("expected traversal error")
	}
}
