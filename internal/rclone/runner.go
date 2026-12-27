package rclone

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rclone-easy/internal/model"
	"rclone-easy/internal/platform"
	"rclone-easy/internal/store"
)

const (
	maxLiveLogLines = 1000
	maxScanToken    = 256 * 1024
)

// Event là sự kiện phát qua SSE cho giao diện thời gian thực.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// CreateCryptRequest là yêu cầu tạo mới một remote mã hóa (crypt) trên Google Drive.
type CreateCryptRequest struct {
	CryptName          string `json:"crypt_name"`
	BaseRemote         string `json:"base_remote"`
	FolderName         string `json:"folder_name"`
	Password           string `json:"password"`
	Salt               string `json:"salt"`
	FilenameEncryption string `json:"filename_encryption"` // "standard" | "obfuscate" | "off"
	DirNameEncryption  bool   `json:"dir_name_encryption"`
}

var (
	cryptNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	progressPctRe = regexp.MustCompile(`^(?:Transferred:\s*)?(.+?),\s*(\d{1,3})%\s*,\s*([^,]+?)(?:,\s*ETA\s*([^\s,]+))?$`)
	progressNoPct = regexp.MustCompile(`^(?:Transferred:\s*)?(\d+(?:\.\d+)?\s*(?:B|KiB|MiB|GiB|TiB|KB|MB|GB|TB|Byte|Bytes)\s*/\s*\S+),\s*([^,]+?)(?:,\s*ETA\s*([^\s,]+))?$`)
)

// DiscoverRclone tìm rclone.exe/rclone theo thứ tự ưu tiên và đọc phiên bản.
func DiscoverRclone(configuredPath, appDir string) (resolvedPath string, version string, found bool) {
	candidates := []string{}
	if p := strings.TrimSpace(strings.Trim(configuredPath, `"`)); p != "" {
		candidates = append(candidates, p)
	}
	if appDir != "" {
		candidates = append(candidates,
			filepath.Join(appDir, "rclone.exe"),
			filepath.Join(appDir, "rclone"),
		)
	}
	if p, err := exec.LookPath("rclone"); err == nil {
		candidates = append(candidates, p)
	}
	if runtime.GOOS == "windows" {
		if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
			candidates = append(candidates, filepath.Join(localApp, "Microsoft", "WinGet", "Links", "rclone.exe"))
		}
		if home := os.Getenv("USERPROFILE"); home != "" {
			candidates = append(candidates, filepath.Join(home, "scoop", "shims", "rclone.exe"))
		}
		candidates = append(candidates,
			`C:\ProgramData\chocolatey\bin\rclone.exe`,
			`C:\rclone\rclone.exe`,
			`C:\Program Files\rclone\rclone.exe`,
		)
	}

	seen := map[string]bool{}
	for _, cand := range candidates {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		key := strings.ToLower(cand)
		if seen[key] {
			continue
		}
		seen[key] = true

		st, err := os.Stat(cand)
		if err != nil || st.IsDir() {
			continue
		}
		ver := probeVersion(cand)
		if ver != "" {
			return cand, ver, true
		}
	}
	return "", "", false
}

func probeVersion(rclonePath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rclonePath, "version")
	platform.ConfigureHiddenCmd(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

// ListRemotes liệt kê toàn bộ remote và sắp xếp remote mã hóa (crypt) lên đầu danh sách.
func ListRemotes(ctx context.Context, rclonePath string) ([]model.RemoteInfo, error) {
	if strings.TrimSpace(rclonePath) == "" {
		return nil, errors.New("chưa tìm thấy rclone")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, rclonePath, "listremotes", "--long")
	platform.ConfigureHiddenCmd(cmd)
	out, err := cmd.Output()
	if err != nil {
		// Dự phòng khi bản rclone quá cũ chưa hỗ trợ --long
		cmd2 := exec.CommandContext(ctx, rclonePath, "listremotes")
		platform.ConfigureHiddenCmd(cmd2)
		out2, err2 := cmd2.Output()
		if err2 != nil {
			return nil, fmt.Errorf("không thể liệt kê remote rclone: %w", err)
		}
		return parseRemotesPlain(string(out2)), nil
	}

	remotes := parseRemotesLong(string(out))
	sort.SliceStable(remotes, func(i, j int) bool {
		if remotes[i].IsCrypt != remotes[j].IsCrypt {
			return remotes[i].IsCrypt
		}
		return strings.ToLower(remotes[i].Name) < strings.ToLower(remotes[j].Name)
	})
	return remotes, nil
}

func parseRemotesLong(raw string) []model.RemoteInfo {
	remotes := []model.RemoteInfo{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		name := NormalizeRemoteName(fields[0])
		rtype := "unknown"
		if len(fields) >= 2 {
			rtype = strings.ToLower(strings.TrimSpace(fields[1]))
		}
		remotes = append(remotes, model.RemoteInfo{
			Name:    name,
			Type:    rtype,
			IsCrypt: rtype == "crypt",
		})
	}
	return remotes
}

func parseRemotesPlain(raw string) []model.RemoteInfo {
	remotes := []model.RemoteInfo{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		remotes = append(remotes, model.RemoteInfo{
			Name:    NormalizeRemoteName(line),
			Type:    "unknown",
			IsCrypt: false,
		})
	}
	return remotes
}

// ListRemoteDirs liệt kê thư mục con trên remote để người dùng duyệt trực quan.
func ListRemoteDirs(ctx context.Context, rclonePath, remote, subpath string) ([]string, error) {
	if strings.TrimSpace(rclonePath) == "" {
		return nil, errors.New("chưa tìm thấy rclone")
	}
	target, err := FormatEndpoint(model.Endpoint{Type: "remote", Remote: remote, Path: subpath})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, rclonePath, "lsf", "--dirs-only", "--format", "p", target)
	platform.ConfigureHiddenCmd(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("không thể duyệt thư mục trên %s: %s", target, msg)
	}

	dirs := []string{}
	for _, line := range strings.Split(string(out), "\n") {
		d := strings.TrimSpace(line)
		d = strings.TrimSuffix(d, "/")
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i]) < strings.ToLower(dirs[j])
	})
	return dirs, nil
}

// CreateCryptRemote gọi `rclone config create <name> crypt ...` để tạo remote mã hóa trên Google Drive.
// Mật khẩu và Salt tuyệt đối không được ghi log, không lưu vào rclone-easy.json và được xóa khỏi thông báo lỗi.
func CreateCryptRemote(ctx context.Context, rclonePath string, req CreateCryptRequest) error {
	if strings.TrimSpace(rclonePath) == "" {
		return errors.New("chưa tìm thấy rclone")
	}
	name := strings.TrimSuffix(strings.TrimSpace(req.CryptName), ":")
	if !cryptNameRe.MatchString(name) {
		return errors.New("tên remote mã hóa chỉ nên gồm chữ cái, số, gạch dưới (_), gạch ngang (-) hoặc dấu chấm (.)")
	}
	baseRemote := NormalizeRemoteName(req.BaseRemote)
	if baseRemote == "" {
		return errors.New("chưa chọn remote Google Drive gốc")
	}
	if strings.EqualFold(name+":", baseRemote) {
		return errors.New("tên remote mã hóa không được trùng với remote Google Drive gốc")
	}
	folder, err := normalizeSubpath(req.FolderName)
	if err != nil || folder == "" {
		return errors.New("vui lòng nhập tên thư mục chứa dữ liệu mã hóa trên Google Drive (ví dụ: VaultEncrypted)")
	}
	if req.Password == "" {
		return errors.New("mật khẩu mã hóa không được để trống")
	}

	enc := strings.ToLower(strings.TrimSpace(req.FilenameEncryption))
	if enc == "" {
		enc = "standard"
	}
	if enc != "standard" && enc != "obfuscate" && enc != "off" {
		return errors.New("chế độ mã hóa tên file không hợp lệ")
	}
	dirEnc := "false"
	if req.DirNameEncryption {
		dirEnc = "true"
	}

	args := []string{
		"config", "create", name, "crypt",
		"remote=" + baseRemote + folder,
		"filename_encryption=" + enc,
		"directory_name_encryption=" + dirEnc,
		"password=" + req.Password,
	}
	if req.Salt != "" {
		args = append(args, "password2="+req.Salt)
	}

	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rclonePath, args...)
	platform.ConfigureHiddenCmd(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if req.Password != "" {
			msg = strings.ReplaceAll(msg, req.Password, "***")
		}
		if req.Salt != "" {
			msg = strings.ReplaceAll(msg, req.Salt, "***")
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("không thể tạo remote mã hóa %q: %s", name, msg)
	}
	return nil
}

// ParseProgressLine phân tích dòng thống kê từ `rclone --stats-one-line`.
func ParseProgressLine(line string) (model.ProgressInfo, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return model.ProgressInfo{}, false
	}
	// Bỏ tiền tố timestamp INFO/NOTICE nếu có (ví dụ: "2026/12/27 08:00:01 INFO  : ")
	if idx := strings.Index(trimmed, " : "); idx >= 0 && idx < 48 {
		trimmed = strings.TrimSpace(trimmed[idx+3:])
	}

	if m := progressPctRe.FindStringSubmatch(trimmed); m != nil {
		pct, _ := strconv.Atoi(m[2])
		eta := ""
		if len(m) >= 5 {
			eta = strings.TrimSpace(m[4])
		}
		return model.ProgressInfo{
			Transferred: strings.TrimSpace(m[1]),
			Percent:     pct,
			HasPercent:  true,
			Speed:       strings.TrimSpace(m[3]),
			ETA:         eta,
			RawLine:     trimmed,
		}, true
	}
	if m := progressNoPct.FindStringSubmatch(trimmed); m != nil {
		eta := ""
		if len(m) >= 4 {
			eta = strings.TrimSpace(m[3])
		}
		return model.ProgressInfo{
			Transferred: strings.TrimSpace(m[1]),
			HasPercent:  false,
			Speed:       strings.TrimSpace(m[2]),
			ETA:         eta,
			RawLine:     trimmed,
		}, true
	}
	return model.ProgressInfo{}, false
}

// Manager quản lý việc chạy tiến trình rclone (tối đa 1 tác vụ/batch tại một thời điểm) và phát SSE.
type Manager struct {
	mu          sync.Mutex
	store       *store.Store
	running     bool
	cancelFn    context.CancelFunc
	cancelled   bool
	state       model.RunState
	subscribers map[chan Event]struct{}
}

// NewManager khởi tạo Manager gắn với JSON Store.
func NewManager(s *store.Store) *Manager {
	return &Manager{
		store:       s,
		subscribers: map[chan Event]struct{}{},
		state: model.RunState{
			Items: []model.ItemRunState{},
			Logs:  []string{},
		},
	}
}

// Subscribe đăng ký nhận sự kiện thời gian thực. Trả về channel và hàm hủy đăng ký.
func (m *Manager) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 128)
	m.mu.Lock()
	m.subscribers[ch] = struct{}{}
	m.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			m.mu.Lock()
			delete(m.subscribers, ch)
			close(ch)
			m.mu.Unlock()
		})
	}
	return ch, unsub
}

func (m *Manager) broadcastLocked(ev Event) {
	for ch := range m.subscribers {
		select {
		case ch <- ev:
		default:
			// Tránh block runner khi 1 client SSE đọc chậm.
		}
	}
}

// IsRunning cho biết hiện có tác vụ rclone nào đang chạy hay không.
func (m *Manager) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

func (m *Manager) stateLocked() model.RunState {
	cp := m.state
	cp.Items = append([]model.ItemRunState{}, m.state.Items...)
	cp.Logs = append([]string{}, m.state.Logs...)
	if m.state.Progress != nil {
		p := *m.state.Progress
		cp.Progress = &p
	}
	return cp
}

func cloneHistoryEntry(h model.HistoryEntry) model.HistoryEntry {
	cp := h
	if h.Items != nil {
		cp.Items = append([]model.HistoryItemResult{}, h.Items...)
	}
	if h.Config != nil {
		c := *h.Config
		c.Excludes = append([]string{}, h.Config.Excludes...)
		c.Includes = append([]string{}, h.Config.Includes...)
		cp.Config = &c
	}
	if h.GroupSnapshot != nil {
		gs := *h.GroupSnapshot
		gs.Folders = append([]model.FolderMapping{}, h.GroupSnapshot.Folders...)
		gs.Excludes = append([]string{}, h.GroupSnapshot.Excludes...)
		gs.Includes = append([]string{}, h.GroupSnapshot.Includes...)
		cp.GroupSnapshot = &gs
	}
	return cp
}

// State trả về bản chụp trạng thái tiến trình hiện tại.
func (m *Manager) State() model.RunState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked()
}

// Stop dừng tiến trình rclone (và các thư mục còn lại trong batch nếu đang chạy nhóm).
func (m *Manager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running || m.cancelFn == nil {
		return errors.New("hiện không có tác vụ nào đang chạy")
	}
	m.cancelled = true
	m.cancelFn()
	return nil
}

func (m *Manager) appendLogLocked(line string) {
	m.state.Logs = append(m.state.Logs, line)
	if len(m.state.Logs) > maxLiveLogLines {
		m.state.Logs = m.state.Logs[len(m.state.Logs)-maxLiveLogLines:]
	}
}

func scanCRLF(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' {
			return i + 1, data[:i], nil
		}
		if data[i] == '\r' {
			if i+1 < len(data) && data[i+1] == '\n' {
				return i + 2, data[:i], nil
			}
			if i+1 < len(data) || atEOF {
				return i + 1, data[:i], nil
			}
			return 0, nil, nil
		}
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (m *Manager) execRcloneStreaming(ctx context.Context, rclonePath string, args []string, prefix string) (exitCode int, logText string, errSummary string) {
	cmd := exec.CommandContext(ctx, rclonePath, args...)
	platform.ConfigureHiddenCmd(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return -1, "", fmt.Sprintf("không thể mở stdout: %v", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return -1, "", fmt.Sprintf("không thể mở stderr: %v", err)
	}

	if err := cmd.Start(); err != nil {
		return -1, "", fmt.Sprintf("không thể khởi chạy rclone: %v", err)
	}

	var logMu sync.Mutex
	var logBuf bytes.Buffer
	lastErrLine := ""

	readPipe := func(r io.Reader, isStderr bool) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 16*1024), maxScanToken)
		sc.Split(scanCRLF)
		for sc.Scan() {
			rawLine := sc.Text()
			if strings.TrimSpace(rawLine) == "" {
				continue
			}
			if prog, ok := ParseProgressLine(rawLine); ok {
				m.mu.Lock()
				m.state.Progress = &prog
				m.broadcastLocked(Event{Type: "job_progress", Data: prog})
				m.mu.Unlock()
				continue
			}
			display := rawLine
			if prefix != "" {
				display = prefix + " " + rawLine
			}
			logMu.Lock()
			logBuf.WriteString(display)
			logBuf.WriteByte('\n')
			lower := strings.ToLower(rawLine)
			if isStderr || strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "critical") {
				lastErrLine = rawLine
			}
			logMu.Unlock()

			m.mu.Lock()
			m.appendLogLocked(display)
			m.broadcastLocked(Event{Type: "job_log", Data: map[string]string{"line": display}})
			m.mu.Unlock()
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		readPipe(stdout, false)
	}()
	go func() {
		defer wg.Done()
		readPipe(stderr, true)
	}()

	wg.Wait()
	waitErr := cmd.Wait()
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
		if lastErrLine != "" {
			errSummary = lastErrLine
		} else {
			errSummary = waitErr.Error()
		}
	}
	return exitCode, logBuf.String(), errSummary
}

// StartSingle chạy 1 lệnh rclone đơn lẻ.
func (m *Manager) StartSingle(rclonePath string, cfg model.JobConfig, dryRun bool, presetID, presetName string) (model.HistoryEntry, error) {
	if strings.TrimSpace(rclonePath) == "" {
		return model.HistoryEntry{}, errors.New("chưa tìm thấy rclone")
	}
	args, err := BuildArgs(cfg, dryRun)
	if err != nil {
		return model.HistoryEntry{}, err
	}
	preview := FormatCommandPreview("rclone", args)

	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return model.HistoryEntry{}, errors.New("đang có một tác vụ khác đang chạy, vui lòng chờ hoàn tất hoặc bấm Dừng")
	}
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now()
	histID := store.NewID("his")
	cfgCopy := cfg
	entry := model.HistoryEntry{
		ID:             histID,
		Kind:           "single",
		PresetID:       presetID,
		PresetName:     presetName,
		Config:         &cfgCopy,
		CommandPreview: preview,
		DryRun:         dryRun && model.ActionSupportsDryRun(cfg.Action),
		Status:         "running",
		TotalCount:     1,
		StartedAt:      now.Format(time.RFC3339),
	}

	if m.store != nil {
		if err := m.store.AddHistory(entry); err != nil {
			cancel()
			m.mu.Unlock()
			return model.HistoryEntry{}, err
		}
	}

	title := strings.ToUpper(cfg.Action)
	if presetName != "" {
		title = presetName
	}
	m.running = true
	m.cancelled = false
	m.cancelFn = cancel
	m.state = model.RunState{
		Running:          true,
		Status:           "running",
		Kind:             "single",
		HistoryID:        histID,
		Title:            title,
		Action:           cfg.Action,
		DryRun:           entry.DryRun,
		CommandPreview:   preview,
		StartedAt:        entry.StartedAt,
		CurrentItemIndex: 0,
		TotalItems:       1,
		Items:            []model.ItemRunState{},
		Logs:             []string{"$ " + preview},
	}
	m.broadcastLocked(Event{Type: "job_start", Data: m.stateLocked()})
	retEntry := cloneHistoryEntry(entry)
	m.mu.Unlock()

	go func() {
		defer cancel()
		exitCode, logText, errSum := m.execRcloneStreaming(ctx, rclonePath, args, "")
		finished := time.Now()
		dur := finished.Sub(now).Milliseconds()

		m.mu.Lock()
		wasCancelled := m.cancelled
		m.mu.Unlock()

		status := "success"
		if wasCancelled {
			status = "cancelled"
			errSum = "Đã dừng bởi người dùng"
			entry.SkippedCount = 0
		} else if exitCode != 0 {
			status = "failed"
			entry.FailedCount = 1
		} else {
			entry.SuccessCount = 1
		}

		entry.Status = status
		entry.ExitCode = exitCode
		entry.FinishedAt = finished.Format(time.RFC3339)
		entry.DurationMs = dur
		entry.LogTail = "$ " + preview + "\n" + logText
		entry.ErrorSummary = errSum

		if m.store != nil {
			_ = m.store.UpdateHistory(entry)
			if presetID != "" && status == "success" {
				_ = m.store.TouchPresetRun(presetID)
			}
		}

		m.mu.Lock()
		m.running = false
		m.cancelFn = nil
		m.cancelled = false
		m.state.Running = false
		m.state.Status = status
		m.state.DurationMs = dur
		m.broadcastLocked(Event{Type: "job_end", Data: cloneHistoryEntry(entry)})
		m.mu.Unlock()
	}()

	return retEntry, nil
}

// StartGroup chạy tuần tự nhiều thư mục local vào cùng 1 đích mã hóa trên Google Drive.
func (m *Manager) StartGroup(rclonePath string, g model.SyncGroup, onlyFolderIDs []string, dryRun bool) (model.HistoryEntry, error) {
	if strings.TrimSpace(rclonePath) == "" {
		return model.HistoryEntry{}, errors.New("chưa tìm thấy rclone")
	}
	now := time.Now()
	batchStamp := now.Format("20060102_150405")
	plan, err := BuildGroupPlan(g, onlyFolderIDs, dryRun, batchStamp)
	if err != nil {
		return model.HistoryEntry{}, err
	}

	previewLines := make([]string, 0, len(plan))
	items := make([]model.HistoryItemResult, 0, len(plan))
	itemStates := make([]model.ItemRunState, 0, len(plan))
	for i, pj := range plan {
		previewLines = append(previewLines, fmt.Sprintf("[%d/%d] %s", i+1, len(plan), pj.CommandPreview))
		items = append(items, model.HistoryItemResult{
			FolderID:       pj.Folder.ID,
			LocalPath:      pj.Folder.LocalPath,
			RemoteTarget:   pj.RemoteTarget,
			CommandPreview: pj.CommandPreview,
			Status:         "pending",
		})
		itemStates = append(itemStates, model.ItemRunState{
			FolderID:     pj.Folder.ID,
			LocalPath:    pj.Folder.LocalPath,
			RemoteTarget: pj.RemoteTarget,
			Status:       "pending",
		})
	}
	combinedPreview := strings.Join(previewLines, "\n")

	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return model.HistoryEntry{}, errors.New("đang có một tác vụ khác đang chạy, vui lòng chờ hoàn tất hoặc bấm Dừng")
	}
	ctx, cancel := context.WithCancel(context.Background())
	histID := store.NewID("his")
	grpCopy := g
	entry := model.HistoryEntry{
		ID:             histID,
		Kind:           "group",
		GroupID:        g.ID,
		GroupName:      g.Name,
		GroupSnapshot:  &grpCopy,
		CommandPreview: combinedPreview,
		DryRun:         dryRun,
		Status:         "running",
		TotalCount:     len(plan),
		Items:          items,
		StartedAt:      now.Format(time.RFC3339),
	}
	if m.store != nil {
		if err := m.store.AddHistory(entry); err != nil {
			cancel()
			m.mu.Unlock()
			return model.HistoryEntry{}, err
		}
	}

	title := g.Name
	if strings.TrimSpace(title) == "" {
		title = "Đồng bộ nhóm thư mục"
	}
	m.running = true
	m.cancelled = false
	m.cancelFn = cancel
	m.state = model.RunState{
		Running:          true,
		Status:           "running",
		Kind:             "group",
		HistoryID:        histID,
		Title:            title,
		Action:           g.Mode,
		DryRun:           dryRun,
		CommandPreview:   combinedPreview,
		StartedAt:        entry.StartedAt,
		CurrentItemIndex: 0,
		TotalItems:       len(plan),
		Items:            itemStates,
		Logs:             []string{},
	}
	m.broadcastLocked(Event{Type: "job_start", Data: m.stateLocked()})
	retEntry := cloneHistoryEntry(entry)
	m.mu.Unlock()

	go func() {
		defer cancel()
		var allLog bytes.Buffer
		firstErr := ""
		successCnt := 0
		failedCnt := 0
		skippedCnt := 0
		stopBatch := false

		for i, pj := range plan {
			m.mu.Lock()
			wasCancelled := m.cancelled
			if wasCancelled || stopBatch {
				entry.Items[i].Status = "cancelled"
				if stopBatch && !wasCancelled {
					entry.Items[i].Status = "skipped"
					entry.Items[i].ErrorSummary = "Bỏ qua do tùy chọn dừng khi gặp lỗi"
					skippedCnt++
				}
				m.state.Items[i].Status = entry.Items[i].Status
				m.state.Items[i].ErrorSummary = entry.Items[i].ErrorSummary
				m.broadcastLocked(Event{Type: "job_item_end", Data: map[string]any{
					"index": i,
					"item":  m.state.Items[i],
				}})
				m.mu.Unlock()
				continue
			}

			m.state.CurrentItemIndex = i
			m.state.Progress = nil
			m.state.Items[i].Status = "running"
			entry.Items[i].Status = "running"
			header := fmt.Sprintf("━━━ [%d/%d] %s ⇄ %s ━━━", i+1, len(plan), pj.Folder.LocalPath, pj.RemoteTarget)
			m.appendLogLocked(header)
			m.broadcastLocked(Event{Type: "job_item_start", Data: map[string]any{
				"index":   i,
				"item":    m.state.Items[i],
				"command": pj.CommandPreview,
			}})
			m.broadcastLocked(Event{Type: "job_log", Data: map[string]string{"line": header}})
			m.mu.Unlock()

			allLog.WriteString(header + "\n$ " + pj.CommandPreview + "\n")
			itemStart := time.Now()

			// Kiểm tra an toàn trước khi gọi rclone (tránh xóa sạch Drive nếu thư mục local rỗng hoặc ổ đĩa rời chưa cắm).
			preflightErr := ""
			if g.Mode != "restore" {
				st, statErr := os.Stat(pj.Folder.LocalPath)
				if statErr != nil || !st.IsDir() {
					preflightErr = "Thư mục local không tồn tại hoặc ổ đĩa chưa được kết nối"
				} else if g.Mode == "sync" && g.GuardEmptyLocal {
					dirents, rdErr := os.ReadDir(pj.Folder.LocalPath)
					if rdErr != nil {
						preflightErr = fmt.Sprintf("Không thể đọc thư mục local: %v", rdErr)
					} else if len(dirents) == 0 {
						preflightErr = "Đã chặn Sync vì thư mục local đang rỗng (bảo vệ dữ liệu trên Drive)"
					}
				}
			} else {
				// Khi khôi phục về máy, đảm bảo thư mục đích tồn tại nếu không phải dry-run.
				if !dryRun {
					if mkErr := os.MkdirAll(pj.Folder.LocalPath, 0o755); mkErr != nil {
						preflightErr = fmt.Sprintf("Không thể tạo thư mục khôi phục trên máy: %v", mkErr)
					}
				}
			}

			var exitCode int
			var itemLog string
			var errSum string
			if preflightErr != "" {
				exitCode = -1
				errSum = preflightErr
				itemLog = "[BẢO VỆ AN TOÀN] " + preflightErr + "\n"
				m.mu.Lock()
				m.appendLogLocked(strings.TrimSpace(itemLog))
				m.broadcastLocked(Event{Type: "job_log", Data: map[string]string{"line": strings.TrimSpace(itemLog)}})
				m.mu.Unlock()
			} else {
				prefix := fmt.Sprintf("[%d/%d]", i+1, len(plan))
				exitCode, itemLog, errSum = m.execRcloneStreaming(ctx, rclonePath, pj.Args, prefix)
			}

			itemDur := time.Since(itemStart).Milliseconds()
			allLog.WriteString(itemLog)

			m.mu.Lock()
			itemCancelled := m.cancelled
			entry.Items[i].ExitCode = exitCode
			entry.Items[i].DurationMs = itemDur
			entry.Items[i].LogTail = "$ " + pj.CommandPreview + "\n" + itemLog
			entry.Items[i].ErrorSummary = errSum

			if itemCancelled {
				entry.Items[i].Status = "cancelled"
				entry.Items[i].ErrorSummary = "Đã dừng bởi người dùng"
			} else if exitCode == 0 {
				entry.Items[i].Status = "success"
				successCnt++
			} else {
				entry.Items[i].Status = "failed"
				failedCnt++
				if firstErr == "" {
					firstErr = fmt.Sprintf("%s: %s", pj.Folder.LocalPath, errSum)
				}
				if g.StopOnError {
					stopBatch = true
				}
			}

			m.state.Items[i].Status = entry.Items[i].Status
			m.state.Items[i].DurationMs = itemDur
			m.state.Items[i].ErrorSummary = entry.Items[i].ErrorSummary
			m.broadcastLocked(Event{Type: "job_item_end", Data: map[string]any{
				"index": i,
				"item":  m.state.Items[i],
			}})
			m.mu.Unlock()
		}

		finished := time.Now()
		m.mu.Lock()
		wasCancelled := m.cancelled
		m.mu.Unlock()

		status := "success"
		exitCode := 0
		if wasCancelled {
			status = "cancelled"
			exitCode = -1
			firstErr = "Đã dừng bởi người dùng"
		} else if failedCnt == 0 && successCnt == len(plan) {
			status = "success"
		} else if successCnt > 0 && failedCnt > 0 {
			status = "partial"
			exitCode = 1
		} else {
			status = "failed"
			exitCode = 1
		}

		dur := finished.Sub(now).Milliseconds()
		entry.Status = status
		entry.ExitCode = exitCode
		entry.SuccessCount = successCnt
		entry.FailedCount = failedCnt
		entry.SkippedCount = skippedCnt
		entry.FinishedAt = finished.Format(time.RFC3339)
		entry.DurationMs = dur
		entry.LogTail = allLog.String()
		entry.ErrorSummary = firstErr

		if m.store != nil {
			_ = m.store.UpdateHistory(entry)
			if g.ID != "" && (status == "success" || status == "partial") {
				_ = m.store.TouchSyncGroupRun(g.ID)
			}
		}

		m.mu.Lock()
		m.running = false
		m.cancelFn = nil
		m.cancelled = false
		m.state.Running = false
		m.state.Status = status
		m.state.DurationMs = dur
		m.broadcastLocked(Event{Type: "job_end", Data: cloneHistoryEntry(entry)})
		m.mu.Unlock()
	}()

	return retEntry, nil
}
