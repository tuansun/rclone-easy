package rclone

import (
	"errors"
	"fmt"
	"strings"

	"rclone-easy/internal/model"
)

// PlannedFolderJob là kế hoạch chạy cụ thể cho 1 thư mục trong SyncGroup.
type PlannedFolderJob struct {
	Folder         model.FolderMapping `json:"folder"`
	RemoteTarget   string              `json:"remote_target"`
	Config         model.JobConfig     `json:"config"`
	Args           []string            `json:"-"`
	CommandPreview string              `json:"command_preview"`
}

func normalizeSubpath(sub string) (string, error) {
	if invalidSubpathChars.MatchString(sub) {
		return "", errors.New("tên thư mục con trên Drive chứa ký tự điều khiển không hợp lệ")
	}
	if strings.Contains(sub, ":") {
		return "", errors.New("tên thư mục con trên Drive không được chứa dấu ':'")
	}
	s := strings.ReplaceAll(strings.TrimSpace(sub), `\`, "/")
	s = strings.Trim(s, "/")
	if s == "" {
		return "", nil
	}
	parts := strings.Split(s, "/")
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if p == ".." || p == "." {
			return "", errors.New("tên thư mục con trên Drive không được chứa '.' hoặc '..'")
		}
		clean = append(clean, p)
	}
	return strings.Join(clean, "/"), nil
}

// ValidateSyncGroup kiểm tra xung đột tên/đè thư mục con và tính hợp lệ của bộ đồng bộ nhiều thư mục.
func ValidateSyncGroup(g model.SyncGroup, onlyFolderIDs []string) ([]model.FolderMapping, error) {
	mode := strings.ToLower(strings.TrimSpace(g.Mode))
	switch mode {
	case "copy", "sync", "bisync", "restore":
	default:
		return nil, fmt.Errorf("chế độ đồng bộ không hợp lệ: %q", g.Mode)
	}

	if NormalizeRemoteName(g.Remote) == "" {
		return nil, errors.New("chưa chọn Remote mã hóa trên Google Drive")
	}
	if _, err := normalizeSubpath(g.BasePath); err != nil {
		return nil, fmt.Errorf("thư mục gốc trên Drive: %w", err)
	}

	filter := map[string]bool{}
	for _, id := range onlyFolderIDs {
		if strings.TrimSpace(id) != "" {
			filter[strings.TrimSpace(id)] = true
		}
	}

	selected := make([]model.FolderMapping, 0, len(g.Folders))
	for _, f := range g.Folders {
		if len(filter) > 0 {
			if !filter[f.ID] {
				continue
			}
		} else if !f.Enabled {
			continue
		}
		selected = append(selected, f)
	}

	if len(selected) == 0 {
		return nil, errors.New("chưa có thư mục local nào được bật để đồng bộ")
	}

	seenLocal := map[string]model.FolderMapping{}
	type normalizedRemote struct {
		path   string
		folder model.FolderMapping
	}
	remotes := make([]normalizedRemote, 0, len(selected))

	for i := range selected {
		f := &selected[i]
		f.LocalPath = strings.TrimSpace(strings.Trim(f.LocalPath, `"`))
		if f.LocalPath == "" {
			return nil, fmt.Errorf("dòng #%d chưa có đường dẫn thư mục local", i+1)
		}

		sub, err := normalizeSubpath(f.RemoteSubpath)
		if err != nil {
			return nil, fmt.Errorf("thư mục %q: %w", f.LocalPath, err)
		}
		f.RemoteSubpath = sub

		if sub == "" && len(selected) > 1 {
			return nil, fmt.Errorf("thư mục %q đang để trống 'Thư mục con trên Drive'. Khi đồng bộ nhiều thư mục vào cùng 1 đích mã hóa, mỗi thư mục bắt buộc có một thư mục con riêng để tránh ghi đè/xóa nhầm nhau", f.LocalPath)
		}

		lowerSub := strings.ToLower(sub)
		if g.BackupDeleted && mode == "sync" && (lowerSub == "_archive" || strings.HasPrefix(lowerSub, "_archive/")) {
			return nil, fmt.Errorf("thư mục con %q trùng với thư mục lưu trữ an toàn '_Archive'. Vui lòng đổi tên khác", sub)
		}

		normLocal := strings.ToLower(strings.TrimRight(strings.ReplaceAll(f.LocalPath, `\`, "/"), "/"))
		if prev, exists := seenLocal[normLocal]; exists {
			return nil, fmt.Errorf("bị trùng thư mục local: %q xuất hiện nhiều lần (%q và %q)", f.LocalPath, prev.RemoteSubpath, f.RemoteSubpath)
		}
		seenLocal[normLocal] = *f

		for _, prev := range remotes {
			if prev.path == lowerSub {
				return nil, fmt.Errorf("xung đột thư mục đích trên Drive: %q và %q cùng trỏ vào %q", prev.folder.LocalPath, f.LocalPath, f.RemoteSubpath)
			}
			if prev.path != "" && lowerSub != "" {
				if strings.HasPrefix(lowerSub, prev.path+"/") || strings.HasPrefix(prev.path, lowerSub+"/") {
					return nil, fmt.Errorf("thư mục đích trên Drive bị lồng/đè nhau giữa %q (%q) và %q (%q)", prev.folder.LocalPath, prev.folder.RemoteSubpath, f.LocalPath, f.RemoteSubpath)
				}
			} else if prev.path == "" || lowerSub == "" {
				return nil, fmt.Errorf("không thể kết hợp thư mục gốc rỗng với thư mục con %q vì sẽ gây chồng lấn dữ liệu", prev.folder.RemoteSubpath+"/"+f.RemoteSubpath)
			}
		}
		remotes = append(remotes, normalizedRemote{path: lowerSub, folder: *f})
	}

	return selected, nil
}

// BuildGroupPlan xây dựng kế hoạch lệnh rclone chi tiết cho từng thư mục trong SyncGroup.
func BuildGroupPlan(g model.SyncGroup, onlyFolderIDs []string, dryRun bool, batchTimestamp string) ([]PlannedFolderJob, error) {
	selected, err := ValidateSyncGroup(g, onlyFolderIDs)
	if err != nil {
		return nil, err
	}

	mode := strings.ToLower(strings.TrimSpace(g.Mode))
	remoteName := NormalizeRemoteName(g.Remote)
	basePath, _ := normalizeSubpath(g.BasePath)
	action := mode
	if mode == "restore" {
		action = "copy"
	}

	plan := make([]PlannedFolderJob, 0, len(selected))
	for _, f := range selected {
		fullRemoteSub := JoinRemotePath(basePath, f.RemoteSubpath)
		remoteEP := model.Endpoint{
			Type:   "remote",
			Remote: remoteName,
			Path:   fullRemoteSub,
		}
		localEP := model.Endpoint{
			Type: "local",
			Path: f.LocalPath,
		}

		var src, dst model.Endpoint
		if mode == "restore" {
			src, dst = remoteEP, localEP
		} else {
			src, dst = localEP, remoteEP
		}

		backupDir := ""
		if mode == "sync" && g.BackupDeleted && strings.TrimSpace(batchTimestamp) != "" {
			archiveSub := JoinRemotePath(basePath, "_Archive", batchTimestamp, f.RemoteSubpath)
			backupDir = remoteName + archiveSub
		}

		cfg := model.JobConfig{
			Action:       action,
			Source:       src,
			Dest:         dst,
			BackupDir:    backupDir,
			UpdateOnly:   g.UpdateOnly,
			SkipExisting: g.SkipExisting,
			FastList:     g.FastList,
			Checksum:     g.Checksum,
			Resync:       g.Resync,
			Transfers:    g.Transfers,
			Checkers:     g.Checkers,
			BwLimit:      g.BwLimit,
			Excludes:     append([]string{}, g.Excludes...),
			Includes:     append([]string{}, g.Includes...),
			ExtraFlags:   g.ExtraFlags,
		}

		args, err := BuildArgs(cfg, dryRun)
		if err != nil {
			return nil, fmt.Errorf("lỗi cấu hình cho thư mục %q: %w", f.LocalPath, err)
		}
		targetStr, _ := FormatEndpoint(remoteEP)
		plan = append(plan, PlannedFolderJob{
			Folder:         f,
			RemoteTarget:   targetStr,
			Config:         cfg,
			Args:           args,
			CommandPreview: FormatCommandPreview("rclone", args),
		})
	}
	return plan, nil
}
