package rclone

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"rclone-easy/internal/model"
)

var allowedActions = map[string]bool{
	"copy":   true,
	"sync":   true,
	"move":   true,
	"bisync": true,
	"check":  true,
	"ls":     true,
	"size":   true,
	"about":  true,
	"delete": true,
}

var invalidSubpathChars = regexp.MustCompile(`[\x00-\x1f]`)

// NormalizeRemoteName đảm bảo tên remote kết thúc bằng dấu ":".
func NormalizeRemoteName(remote string) string {
	r := strings.TrimSpace(remote)
	r = strings.Trim(r, `"`)
	if r == "" {
		return ""
	}
	if !strings.HasSuffix(r, ":") {
		r += ":"
	}
	return r
}

// JoinRemotePath ghép nhiều đoạn đường dẫn trên remote theo chuẩn dấu "/".
func JoinRemotePath(parts ...string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
		p = strings.Trim(p, "/")
		if p != "" {
			clean = append(clean, p)
		}
	}
	return strings.Join(clean, "/")
}

// FormatEndpoint chuyển đổi Endpoint thành tham số chuỗi hợp lệ cho rclone.
func FormatEndpoint(ep model.Endpoint) (string, error) {
	epType := strings.ToLower(strings.TrimSpace(ep.Type))
	if epType == "" {
		epType = "local"
	}

	switch epType {
	case "local":
		p := strings.TrimSpace(ep.Path)
		p = strings.Trim(p, `"`)
		if p == "" {
			return "", errors.New("chưa chọn đường dẫn thư mục trên máy tính")
		}
		return p, nil
	case "remote":
		r := NormalizeRemoteName(ep.Remote)
		if r == "" {
			return "", errors.New("chưa chọn Cloud Remote")
		}
		sub := JoinRemotePath(ep.Path)
		if sub == "" {
			return r, nil
		}
		return r + sub, nil
	default:
		return "", fmt.Errorf("loại đường dẫn không hợp lệ: %s", ep.Type)
	}
}

// ExtractFolderBaseName lấy tên thư mục cuối cùng cho cả đường dẫn Windows (\) và Unix (/).
func ExtractFolderBaseName(localPath string) string {
	p := strings.TrimSpace(strings.Trim(localPath, `"`))
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "Folder"
	}
	// Xử lý ổ đĩa gốc Windows như "D:" -> "Drive_D"
	if len(p) == 2 && p[1] == ':' {
		return "Drive_" + strings.ToUpper(string(p[0]))
	}
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		p = p[idx+1:]
	}
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, ":", "_")
	if p == "" {
		return "Folder"
	}
	return p
}

// SuggestRemoteSubpath gợi ý tên thư mục con duy nhất trên đích mã hóa, tránh trùng lặp và tránh _Archive.
func SuggestRemoteSubpath(localPath string, existing []string) string {
	base := ExtractFolderBaseName(localPath)
	if strings.EqualFold(base, "_Archive") {
		base = "Archive_User"
	}
	used := map[string]bool{
		"_archive": true,
	}
	for _, ex := range existing {
		norm := strings.ToLower(JoinRemotePath(ex))
		if norm != "" {
			used[norm] = true
		}
	}
	if !used[strings.ToLower(base)] {
		return base
	}
	for i := 2; i < 1000; i++ {
		candidate := fmt.Sprintf("%s_%d", base, i)
		if !used[strings.ToLower(candidate)] {
			return candidate
		}
	}
	return base + "_copy"
}

// SplitArgs tách chuỗi cờ bổ sung theo dấu ngoặc kép/đơn mà không dùng shell.
func SplitArgs(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var args []string
	var cur strings.Builder
	inToken := false
	var quote byte

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' && i+1 < len(raw) && (raw[i+1] == '"' || raw[i+1] == '\\') {
				i++
				cur.WriteByte(raw[i])
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			inToken = true
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteByte(ch)
		inToken = true
	}
	if quote != 0 {
		return nil, errors.New("cờ bổ sung (extra flags) có dấu ngoặc kép chưa đóng")
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}

func hasAnyFlag(args []string, targets ...string) bool {
	for _, a := range args {
		for _, t := range targets {
			if a == t || strings.HasPrefix(a, t+"=") {
				return true
			}
		}
	}
	return false
}

// BuildArgs xây dựng danh sách tham số an toàn cho exec.Command (không ghép chuỗi shell).
func BuildArgs(cfg model.JobConfig, dryRun bool) ([]string, error) {
	action := strings.ToLower(strings.TrimSpace(cfg.Action))
	if !allowedActions[action] {
		return nil, fmt.Errorf("hành động rclone không được hỗ trợ: %q", cfg.Action)
	}

	src, err := FormatEndpoint(cfg.Source)
	if err != nil {
		return nil, fmt.Errorf("nguồn: %w", err)
	}

	args := []string{action, src}
	if model.ActionNeedsDest(action) {
		dst, err := FormatEndpoint(cfg.Dest)
		if err != nil {
			return nil, fmt.Errorf("đích: %w", err)
		}
		args = append(args, dst)
	}

	extra, err := SplitArgs(cfg.ExtraFlags)
	if err != nil {
		return nil, err
	}

	if dryRun && model.ActionSupportsDryRun(action) {
		args = append(args, "--dry-run")
	}

	if bkp := strings.TrimSpace(cfg.BackupDir); bkp != "" && (action == "sync" || action == "copy" || action == "move") {
		args = append(args, "--backup-dir", bkp)
	}

	if action == "copy" || action == "sync" || action == "move" || action == "bisync" {
		if cfg.UpdateOnly {
			args = append(args, "--update")
		}
		if cfg.SkipExisting {
			args = append(args, "--ignore-existing")
		}
		if cfg.Checksum {
			args = append(args, "--checksum")
		}
	}

	if cfg.FastList && action != "about" {
		args = append(args, "--fast-list")
	}
	if cfg.Resync && action == "bisync" {
		args = append(args, "--resync")
	}
	if cfg.DeleteEmptySrcDirs && action == "move" {
		args = append(args, "--delete-empty-src-dirs")
	}

	if model.ActionSupportsStats(action) {
		if cfg.Transfers > 0 {
			args = append(args, "--transfers", strconv.Itoa(cfg.Transfers))
		}
		if cfg.Checkers > 0 {
			args = append(args, "--checkers", strconv.Itoa(cfg.Checkers))
		}
		if bw := strings.TrimSpace(cfg.BwLimit); bw != "" {
			args = append(args, "--bwlimit", bw)
		}
		if ma := strings.TrimSpace(cfg.MaxAge); ma != "" {
			args = append(args, "--max-age", ma)
		}
		if ms := strings.TrimSpace(cfg.MinSize); ms != "" {
			args = append(args, "--min-size", ms)
		}
		for _, ex := range cfg.Excludes {
			if pat := strings.TrimSpace(ex); pat != "" {
				args = append(args, "--exclude", pat)
			}
		}
		for _, inc := range cfg.Includes {
			if pat := strings.TrimSpace(inc); pat != "" {
				args = append(args, "--include", pat)
			}
		}

		if !hasAnyFlag(extra, "--stats") {
			args = append(args, "--stats", "1s")
		}
		if !hasAnyFlag(extra, "--stats-one-line") {
			args = append(args, "--stats-one-line")
		}
		if !hasAnyFlag(extra, "-v", "-vv", "--verbose", "-q", "--quiet") {
			args = append(args, "-v")
		}
	}

	args = append(args, extra...)
	return args, nil
}

// QuoteWinArg bọc dấu ngoặc kép cho tham số khi hiển thị câu lệnh xem trước thân thiện Windows.
func QuoteWinArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if strings.ContainsAny(arg, " \t\"&()[]{}^=;!'+,`~%") {
		return `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
	}
	return arg
}

// FormatCommandPreview tạo chuỗi câu lệnh dễ đọc và copy sang PowerShell/CMD.
func FormatCommandPreview(rcloneDisplay string, args []string) string {
	if strings.TrimSpace(rcloneDisplay) == "" {
		rcloneDisplay = "rclone"
	}
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, QuoteWinArg(rcloneDisplay))
	for _, a := range args {
		parts = append(parts, QuoteWinArg(a))
	}
	return strings.Join(parts, " ")
}
