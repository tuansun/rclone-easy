package rclone

import (
	"reflect"
	"strings"
	"testing"

	"rclone-easy/internal/model"
)

func TestFormatEndpointAndSuggestSubpath(t *testing.T) {
	ep, err := FormatEndpoint(model.Endpoint{Type: "local", Path: ` "D:\My Docs\Hợp đồng" `})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ep != `D:\My Docs\Hợp đồng` {
		t.Fatalf("got %q", ep)
	}

	rep, err := FormatEndpoint(model.Endpoint{Type: "remote", Remote: "gdrive-crypt", Path: `\PC_Backup\TaiLieu/`})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rep != "gdrive-crypt:PC_Backup/TaiLieu" {
		t.Fatalf("got %q", rep)
	}

	if got := SuggestRemoteSubpath(`D:\Work\TaiLieu\`, []string{"tailieu", "Docs"}); got != "TaiLieu_2" {
		t.Fatalf("expected TaiLieu_2, got %q", got)
	}
	if got := SuggestRemoteSubpath(`D:\`, nil); got != "Drive_D" {
		t.Fatalf("expected Drive_D, got %q", got)
	}
	if got := SuggestRemoteSubpath(`D:\_Archive`, nil); got != "Archive_User" {
		t.Fatalf("expected Archive_User, got %q", got)
	}
}

func TestBuildArgs(t *testing.T) {
	cfg := model.JobConfig{
		Action: "sync",
		Source: model.Endpoint{Type: "local", Path: `D:\Tài liệu`},
		Dest:   model.Endpoint{Type: "remote", Remote: "gdrive-crypt:", Path: "PC_Backup/TaiLieu"},
		BackupDir: "gdrive-crypt:PC_Backup/_Archive/20261227/TaiLieu",
		FastList:  true,
		Transfers: 4,
		Checkers:  8,
		Excludes:  []string{"*.tmp", "  ", "Thumbs.db"},
		ExtraFlags: `--drive-chunk-size 64M --log-level INFO`,
	}

	args, err := BuildArgs(cfg, true)
	if err != nil {
		t.Fatalf("BuildArgs failed: %v", err)
	}
	wantPrefix := []string{
		"sync",
		`D:\Tài liệu`,
		"gdrive-crypt:PC_Backup/TaiLieu",
		"--dry-run",
		"--backup-dir",
		"gdrive-crypt:PC_Backup/_Archive/20261227/TaiLieu",
	}
	if !reflect.DeepEqual(args[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("got prefix %v, want %v", args[:len(wantPrefix)], wantPrefix)
	}

	preview := FormatCommandPreview("rclone", args)
	if !strings.Contains(preview, `"D:\Tài liệu"`) || !strings.Contains(preview, "--dry-run") || !strings.Contains(preview, "--stats-one-line") {
		t.Fatalf("unexpected preview: %s", preview)
	}

	// Không cho phép hành động lạ.
	_, err = BuildArgs(model.JobConfig{Action: "rm -rf", Source: model.Endpoint{Type: "local", Path: "/tmp"}}, false)
	if err == nil {
		t.Fatalf("expected error for unsupported action")
	}

	// Báo lỗi ngoặc kép chưa đóng.
	_, err = SplitArgs(`--header "abc`)
	if err == nil {
		t.Fatalf("expected error for unclosed quote")
	}
}
