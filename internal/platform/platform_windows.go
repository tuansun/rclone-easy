//go:build windows

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// LocalDirEntry đại diện cho một ổ đĩa hoặc thư mục con local.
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

// ConfigureHiddenCmd ẩn cửa sổ console đen khi gọi tiến trình con trên Windows.
func ConfigureHiddenCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

// OpenAppWindow mở giao diện bằng Microsoft Edge chế độ ứng dụng (--app), dự phòng Chrome hoặc trình duyệt mặc định.
func OpenAppWindow(url string, preferBrowser bool) error {
	if !preferBrowser {
		candidates := []string{}
		if pf86 := os.Getenv("ProgramFiles(x86)"); pf86 != "" {
			candidates = append(candidates,
				filepath.Join(pf86, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(pf86, "Google", "Chrome", "Application", "chrome.exe"),
			)
		}
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			candidates = append(candidates,
				filepath.Join(pf, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"),
			)
		}
		for _, binName := range []string{"msedge.exe", "chrome.exe"} {
			if p, err := exec.LookPath(binName); err == nil {
				candidates = append(candidates, p)
			}
		}

		for _, exe := range candidates {
			if st, err := os.Stat(exe); err == nil && !st.IsDir() {
				cmd := exec.Command(exe, "--app="+url, "--window-size=1280,860")
				ConfigureHiddenCmd(cmd)
				if err := cmd.Start(); err == nil {
					return nil
				}
			}
		}
	}

	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	ConfigureHiddenCmd(cmd)
	return cmd.Start()
}

// PickFolder mở hộp thoại chọn thư mục gốc của Windows (qua PowerShell STA, không chèn mã từ biến đầu vào).
func PickFolder(ctx context.Context, title, initialDir string) (string, error) {
	script := `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = 'CenterScreen'
$owner.Width = 0
$owner.Height = 0
$owner.Opacity = 0
$owner.ShowInTaskbar = $false
$owner.Show() | Out-Null
$owner.Activate() | Out-Null
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.ShowNewFolderButton = $true
if ($env:RCLONE_EASY_TITLE) { $dialog.Description = $env:RCLONE_EASY_TITLE }
if ($env:RCLONE_EASY_INIT_DIR -and (Test-Path -LiteralPath $env:RCLONE_EASY_INIT_DIR)) {
    $dialog.SelectedPath = $env:RCLONE_EASY_INIT_DIR
}
$res = $dialog.ShowDialog($owner)
$owner.Dispose()
if ($res -eq [System.Windows.Forms.DialogResult]::OK) {
    [Console]::Out.Write($dialog.SelectedPath)
}
`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
	cmd.Env = append(os.Environ(),
		"RCLONE_EASY_TITLE="+title,
		"RCLONE_EASY_INIT_DIR="+initialDir,
	)
	ConfigureHiddenCmd(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("không thể mở hộp thoại chọn thư mục Windows: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// PickFile mở hộp thoại chọn file gốc của Windows (ví dụ chọn rclone.exe).
func PickFile(ctx context.Context, title, filter string) (string, error) {
	if strings.TrimSpace(filter) == "" {
		filter = "All files (*.*)|*.*"
	}
	script := `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = 'CenterScreen'
$owner.Width = 0
$owner.Height = 0
$owner.Opacity = 0
$owner.ShowInTaskbar = $false
$owner.Show() | Out-Null
$owner.Activate() | Out-Null
$dialog = New-Object System.Windows.Forms.OpenFileDialog
if ($env:RCLONE_EASY_TITLE) { $dialog.Title = $env:RCLONE_EASY_TITLE }
if ($env:RCLONE_EASY_FILTER) { $dialog.Filter = $env:RCLONE_EASY_FILTER }
$res = $dialog.ShowDialog($owner)
$owner.Dispose()
if ($res -eq [System.Windows.Forms.DialogResult]::OK) {
    [Console]::Out.Write($dialog.FileName)
}
`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
	cmd.Env = append(os.Environ(),
		"RCLONE_EASY_TITLE="+title,
		"RCLONE_EASY_FILTER="+filter,
	)
	ConfigureHiddenCmd(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("không thể mở hộp thoại chọn file Windows: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// OpenRcloneConfig mở cửa sổ CMD tương tác chạy `rclone config` để kết nối Google Drive.
func OpenRcloneConfig(rclonePath string) error {
	script := `
$bin = $env:RCLONE_EASY_BIN
if (-not $bin) { $bin = 'rclone' }
$arg = '/k "' + $bin + '" config'
Start-Process -FilePath 'cmd.exe' -ArgumentList $arg
`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "RCLONE_EASY_BIN="+rclonePath)
	ConfigureHiddenCmd(cmd)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("không thể mở cửa sổ rclone config: %w", err)
	}
	return nil
}

// RevealInFileManager mở Windows Explorer và chọn sẵn file rclone-easy.json.
func RevealInFileManager(filePath string) error {
	cleaned := filepath.Clean(filePath)
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: fmt.Sprintf(`explorer.exe /select,"%s"`, cleaned),
	}
	return cmd.Start()
}

// ListLocalDir liệt kê ổ đĩa (khi dir rỗng) hoặc thư mục con trên Windows.
func ListLocalDir(dir string) (LocalDirListing, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		entries := []LocalDirEntry{}
		for ch := 'A'; ch <= 'Z'; ch++ {
			root := fmt.Sprintf("%c:\\", ch)
			if _, err := os.Stat(root); err == nil {
				entries = append(entries, LocalDirEntry{Name: root, Path: root})
			}
		}
		return LocalDirListing{Current: "", Parent: "", Entries: entries}, nil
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
	if strings.EqualFold(parent, cleaned) {
		parent = "" // Quay lại danh sách ổ đĩa
	}
	return LocalDirListing{
		Current: cleaned,
		Parent:  parent,
		Entries: entries,
	}, nil
}
