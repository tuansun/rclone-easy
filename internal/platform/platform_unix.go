//go:build !windows

package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// LocalDirEntry đại diện cho một thư mục con local.
type LocalDirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// LocalDirListing là kết quả duyệt thư mục local.
type LocalDirListing struct {
	Current string          `json:"current"`
	Parent  string          `json:"parent"`
	Entries []LocalDirEntry `json:"entries"`
}

// ConfigureHiddenCmd không cần làm gì trên Linux/macOS.
func ConfigureHiddenCmd(cmd *exec.Cmd) {}

// OpenAppWindow mở URL bằng lệnh mặc định của hệ điều hành.
func OpenAppWindow(url string, _ bool) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("open", url)
	} else {
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

// PickFolder thử dùng zenity nếu có; nếu không sẽ báo để người dùng dùng trình duyệt thư mục tích hợp.
func PickFolder(ctx context.Context, title, initialDir string) (string, error) {
	zenity, err := exec.LookPath("zenity")
	if err != nil {
		return "", errors.New("hộp thoại chọn thư mục gốc chỉ hỗ trợ trên Windows (hoặc cần zenity trên Linux) — hãy dùng nút Duyệt hoặc dán đường dẫn trực tiếp")
	}
	args := []string{"--file-selection", "--directory"}
	if title != "" {
		args = append(args, "--title="+title)
	}
	if initialDir != "" {
		args = append(args, "--filename="+initialDir+string(filepath.Separator))
	}
	cmd := exec.CommandContext(ctx, zenity, args...)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// PickFile thử dùng zenity nếu có.
func PickFile(ctx context.Context, title, _ string) (string, error) {
	zenity, err := exec.LookPath("zenity")
	if err != nil {
		return "", errors.New("hộp thoại chọn file gốc chỉ hỗ trợ trên Windows (hoặc cần zenity trên Linux) — hãy nhập đường dẫn trực tiếp")
	}
	args := []string{"--file-selection"}
	if title != "" {
		args = append(args, "--title="+title)
	}
	cmd := exec.CommandContext(ctx, zenity, args...)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// OpenRcloneConfig mở terminal chạy rclone config nếu môi trường hỗ trợ.
func OpenRcloneConfig(rclonePath string) error {
	if term, err := exec.LookPath("x-terminal-emulator"); err == nil {
		return exec.Command(term, "-e", rclonePath, "config").Start()
	}
	return errors.New("không tìm thấy terminal đồ họa — vui lòng chạy lệnh `rclone config` trực tiếp trong terminal")
}

// RevealInFileManager mở thư mục chứa file dữ liệu.
func RevealInFileManager(filePath string) error {
	dir := filepath.Dir(filePath)
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-R", filePath).Start()
	}
	return exec.Command("xdg-open", dir).Start()
}

// ListLocalDir liệt kê thư mục con trên Linux/macOS để duyệt trực quan trong UI.
func ListLocalDir(dir string) (LocalDirListing, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			home = "/"
		}
		dir = home
	}

	cleaned := filepath.Clean(dir)
	dirents, err := os.ReadDir(cleaned)
	if err != nil {
		return LocalDirListing{}, fmt.Errorf("không thể đọc thư mục %s: %w", cleaned, err)
	}

	entries := []LocalDirEntry{}
	for _, de := range dirents {
		if de.IsDir() {
			entries = append(entries, LocalDirEntry{
				Name: de.Name(),
				Path: filepath.Join(cleaned, de.Name()),
			})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		parent = ""
	}
	return LocalDirListing{
		Current: cleaned,
		Parent:  parent,
		Entries: entries,
	}, nil
}
