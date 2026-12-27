package model

// AppData là cấu trúc gốc được lưu trong file rclone-easy.json cùng thư mục với chương trình.
type AppData struct {
	Version    int            `json:"version"`
	Settings   Settings       `json:"settings"`
	SyncGroups []SyncGroup    `json:"sync_groups"`
	Presets    []Preset       `json:"presets"`
	History    []HistoryEntry `json:"history"`
}

// Settings chứa các thiết lập chung của ứng dụng.
type Settings struct {
	RclonePath       string `json:"rclone_path"`
	DefaultTransfers int    `json:"default_transfers"`
	DefaultCheckers  int    `json:"default_checkers"`
	Theme            string `json:"theme"` // "system" | "light" | "dark"
	MaxHistory       int    `json:"max_history"`
	ConfirmDangerous bool   `json:"confirm_dangerous"`
}

// Endpoint đại diện cho nguồn hoặc đích (máy tính local hoặc cloud remote).
type Endpoint struct {
	Type   string `json:"type"`   // "local" | "remote"
	Remote string `json:"remote"` // Ví dụ: "gdrive-crypt:"
	Path   string `json:"path"`   // Đường dẫn local hoặc thư mục con trên remote
}

// JobConfig mô tả cấu hình của một lệnh rclone đơn lẻ.
type JobConfig struct {
	Action             string   `json:"action"` // copy, sync, move, bisync, check, ls, size, about, delete
	Source             Endpoint `json:"source"`
	Dest               Endpoint `json:"dest"`
	BackupDir          string   `json:"backup_dir,omitempty"` // Tùy chọn --backup-dir (dùng cho _Archive)
	UpdateOnly         bool     `json:"update_only"`
	SkipExisting       bool     `json:"skip_existing"`
	FastList           bool     `json:"fast_list"`
	Checksum           bool     `json:"checksum"`
	Resync             bool     `json:"resync"`
	DeleteEmptySrcDirs bool     `json:"delete_empty_src_dirs"`
	Transfers          int      `json:"transfers"`
	Checkers           int      `json:"checkers"`
	BwLimit            string   `json:"bw_limit"`
	Excludes           []string `json:"excludes"`
	Includes           []string `json:"includes"`
	MaxAge             string   `json:"max_age"`
	MinSize            string   `json:"min_size"`
	ExtraFlags         string   `json:"extra_flags"`
}

// FolderMapping ánh xạ 1 thư mục local tới 1 thư mục con bên trong đích mã hóa trên Drive.
type FolderMapping struct {
	ID            string `json:"id"`
	LocalPath     string `json:"local_path"`
	RemoteSubpath string `json:"remote_subpath"`
	Enabled       bool   `json:"enabled"`
	Note          string `json:"note"`
}

// SyncGroup nhóm nhiều thư mục local cùng đồng bộ vào 1 thư mục gốc mã hóa trên Google Drive.
type SyncGroup struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Pinned          bool            `json:"pinned"`
	Mode            string          `json:"mode"`      // "copy" | "sync" | "bisync" | "restore"
	Remote          string          `json:"remote"`    // Ví dụ: "gdrive-crypt:"
	BasePath        string          `json:"base_path"` // Ví dụ: "PC_Backup" (có thể để trống)
	Folders         []FolderMapping `json:"folders"`
	GuardEmptyLocal bool            `json:"guard_empty_local"`
	BackupDeleted   bool            `json:"backup_deleted"`
	StopOnError     bool            `json:"stop_on_error"`
	UpdateOnly      bool            `json:"update_only"`
	SkipExisting    bool            `json:"skip_existing"`
	FastList        bool            `json:"fast_list"`
	Checksum        bool            `json:"checksum"`
	Resync          bool            `json:"resync"`
	Transfers       int             `json:"transfers"`
	Checkers        int             `json:"checkers"`
	BwLimit         string          `json:"bw_limit"`
	Excludes        []string        `json:"excludes"`
	Includes        []string        `json:"includes"`
	ExtraFlags      string          `json:"extra_flags"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
	LastRunAt       string          `json:"last_run_at"`
	RunCount        int             `json:"run_count"`
}

// Preset là mẫu cấu hình cho tác vụ đơn lẻ để tái sử dụng nhanh.
type Preset struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Pinned      bool      `json:"pinned"`
	Config      JobConfig `json:"config"`
	CreatedAt   string    `json:"created_at"`
	UpdatedAt   string    `json:"updated_at"`
	LastRunAt   string    `json:"last_run_at"`
	RunCount    int       `json:"run_count"`
}

// HistoryItemResult lưu kết quả của từng thư mục trong một lần chạy đồng bộ nhóm.
type HistoryItemResult struct {
	FolderID       string `json:"folder_id"`
	LocalPath      string `json:"local_path"`
	RemoteTarget   string `json:"remote_target"`
	CommandPreview string `json:"command_preview"`
	Status         string `json:"status"` // pending, running, success, failed, skipped, cancelled
	ExitCode       int    `json:"exit_code"`
	DurationMs     int64  `json:"duration_ms"`
	LogTail        string `json:"log_tail"`
	ErrorSummary   string `json:"error_summary"`
}

// HistoryEntry lưu thông tin một lần chạy (cả tác vụ nhóm và tác vụ đơn lẻ).
type HistoryEntry struct {
	ID             string              `json:"id"`
	Kind           string              `json:"kind"` // "group" | "single"
	GroupID        string              `json:"group_id,omitempty"`
	GroupName      string              `json:"group_name,omitempty"`
	GroupSnapshot  *SyncGroup          `json:"group_snapshot,omitempty"`
	PresetID       string              `json:"preset_id,omitempty"`
	PresetName     string              `json:"preset_name,omitempty"`
	Config         *JobConfig          `json:"config,omitempty"`
	CommandPreview string              `json:"command_preview"`
	DryRun         bool                `json:"dry_run"`
	Status         string              `json:"status"` // running, success, partial, failed, cancelled
	ExitCode       int                 `json:"exit_code"`
	TotalCount     int                 `json:"total_count"`
	SuccessCount   int                 `json:"success_count"`
	FailedCount    int                 `json:"failed_count"`
	SkippedCount   int                 `json:"skipped_count"`
	Items          []HistoryItemResult `json:"items,omitempty"`
	StartedAt      string              `json:"started_at"`
	FinishedAt     string              `json:"finished_at"`
	DurationMs     int64               `json:"duration_ms"`
	LogTail        string              `json:"log_tail"`
	ErrorSummary   string              `json:"error_summary"`
}

// RemoteInfo mô tả một remote rclone đã cấu hình.
type RemoteInfo struct {
	Name    string `json:"name"`     // Có dấu ":" ở cuối, ví dụ "gdrive-crypt:"
	Type    string `json:"type"`     // Ví dụ "crypt", "drive"
	IsCrypt bool   `json:"is_crypt"` // true nếu là remote mã hóa
}

// ProgressInfo chứa thông tin tiến độ phân tích từ đầu ra rclone --stats-one-line.
type ProgressInfo struct {
	Transferred string `json:"transferred"`
	Percent     int    `json:"percent"`
	HasPercent  bool   `json:"has_percent"`
	Speed       string `json:"speed"`
	ETA         string `json:"eta"`
	RawLine     string `json:"raw_line"`
}

// ItemRunState biểu diễn trạng thái trực tiếp của từng thư mục trong batch đang chạy.
type ItemRunState struct {
	FolderID     string `json:"folder_id"`
	LocalPath    string `json:"local_path"`
	RemoteTarget string `json:"remote_target"`
	Status       string `json:"status"`
	DurationMs   int64  `json:"duration_ms"`
	ErrorSummary string `json:"error_summary"`
}

// RunState biểu diễn trạng thái tiến trình chạy hiện tại để đồng bộ với giao diện.
type RunState struct {
	Running          bool           `json:"running"`
	Status           string         `json:"status"` // running, success, partial, failed, cancelled
	Kind             string         `json:"kind"`   // "group" | "single"
	HistoryID        string         `json:"history_id"`
	Title            string         `json:"title"`
	Action           string         `json:"action"`
	DryRun           bool           `json:"dry_run"`
	CommandPreview   string         `json:"command_preview"`
	StartedAt        string         `json:"started_at"`
	DurationMs       int64          `json:"duration_ms"`
	CurrentItemIndex int            `json:"current_item_index"`
	TotalItems       int            `json:"total_items"`
	Items            []ItemRunState `json:"items"`
	Progress         *ProgressInfo  `json:"progress"`
	Logs             []string       `json:"logs"`
}

// DefaultSettings trả về thiết lập mặc định an toàn cho Windows 11.
func DefaultSettings() Settings {
	return Settings{
		RclonePath:       "",
		DefaultTransfers: 4,
		DefaultCheckers:  8,
		Theme:            "system",
		MaxHistory:       200,
		ConfirmDangerous: true,
	}
}

// DefaultSyncGroupExcludes trả về danh sách loại trừ phổ biến trên Windows.
func DefaultSyncGroupExcludes() []string {
	return []string{
		"*.tmp",
		"Thumbs.db",
		"desktop.ini",
		"$RECYCLE.BIN/**",
		"System Volume Information/**",
	}
}

// DefaultAppData khởi tạo dữ liệu mặc định cho file rclone-easy.json.
func DefaultAppData() AppData {
	return AppData{
		Version:    1,
		Settings:   DefaultSettings(),
		SyncGroups: []SyncGroup{},
		Presets:    []Preset{},
		History:    []HistoryEntry{},
	}
}

// IsDangerousAction kiểm tra xem hành động có khả năng ghi đè hoặc xóa dữ liệu hay không.
func IsDangerousAction(action string) bool {
	switch action {
	case "sync", "move", "delete", "bisync":
		return true
	default:
		return false
	}
}

// ActionNeedsDest kiểm tra xem lệnh rclone có cần đường dẫn đích hay không.
func ActionNeedsDest(action string) bool {
	switch action {
	case "copy", "sync", "move", "bisync", "check":
		return true
	default:
		return false
	}
}

// ActionSupportsDryRun kiểm tra xem lệnh có hỗ trợ cờ --dry-run hay không.
func ActionSupportsDryRun(action string) bool {
	switch action {
	case "copy", "sync", "move", "bisync", "delete":
		return true
	default:
		return false
	}
}

// ActionSupportsStats kiểm tra xem lệnh có nên bật thống kê tiến độ liên tục hay không.
func ActionSupportsStats(action string) bool {
	switch action {
	case "copy", "sync", "move", "bisync", "check", "delete":
		return true
	default:
		return false
	}
}
