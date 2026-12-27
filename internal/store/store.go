package store

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rclone-easy/internal/model"
)

const (
	DataFileName      = "rclone-easy.json"
	maxSingleLogBytes = 16 * 1024
	maxItemLogBytes   = 6 * 1024
)

// ResolveDataFilePath xác định đường dẫn file rclone-easy.json cùng thư mục với file thực thi.
// Khi chạy qua `go run` (binary nằm trong thư mục tạm), hàm tự rơi về thư mục làm việc hiện tại.
func ResolveDataFilePath(overrideDir string) (string, error) {
	if strings.TrimSpace(overrideDir) != "" {
		abs, err := filepath.Abs(strings.TrimSpace(overrideDir))
		if err != nil {
			return "", fmt.Errorf("không thể chuẩn hóa thư mục dữ liệu: %w", err)
		}
		return filepath.Join(abs, DataFileName), nil
	}

	exe, err := os.Executable()
	if err != nil {
		wd, wdErr := os.Getwd()
		if wdErr != nil {
			return "", fmt.Errorf("không thể xác định thư mục chương trình: %w", err)
		}
		return filepath.Join(wd, DataFileName), nil
	}

	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)

	tmpDir := os.TempDir()
	if tmpDir != "" {
		if resolvedTmp, evalErr := filepath.EvalSymlinks(tmpDir); evalErr == nil {
			tmpDir = resolvedTmp
		}
		cleanDir := strings.ToLower(filepath.Clean(dir))
		cleanTmp := strings.ToLower(filepath.Clean(tmpDir))
		if strings.HasPrefix(cleanDir, cleanTmp) || strings.Contains(cleanDir, string(filepath.Separator)+"go-build") {
			if wd, wdErr := os.Getwd(); wdErr == nil {
				dir = wd
			}
		}
	}

	return filepath.Join(dir, DataFileName), nil
}

// Store quản lý việc đọc/ghi an toàn (thread-safe & atomic) file rclone-easy.json.
type Store struct {
	mu       sync.RWMutex
	filePath string
	data     model.AppData
}

// New mở file rclone-easy.json hiện có hoặc tạo file mặc định ngay trong lần chạy đầu tiên.
func New(filePath string) (*Store, error) {
	s := &Store{
		filePath: filePath,
		data:     model.DefaultAppData(),
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("không thể tạo thư mục lưu dữ liệu %s: %w", dir, err)
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if saveErr := s.saveLocked(); saveErr != nil {
				return nil, saveErr
			}
			return s, nil
		}
		return nil, fmt.Errorf("không thể đọc file dữ liệu %s: %w", filePath, err)
	}

	if len(bytes.TrimSpace(raw)) == 0 {
		s.data = model.DefaultAppData()
		if saveErr := s.saveLocked(); saveErr != nil {
			return nil, saveErr
		}
		return s, nil
	}

	var parsed model.AppData
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("file %s bị lỗi định dạng JSON: %w", filePath, err)
	}
	s.data = normalizeAppData(parsed)
	return s, nil
}

func normalizeAppData(d model.AppData) model.AppData {
	if d.Version <= 0 {
		d.Version = 1
	}
	def := model.DefaultSettings()
	if d.Settings.DefaultTransfers <= 0 {
		d.Settings.DefaultTransfers = def.DefaultTransfers
	}
	if d.Settings.DefaultCheckers <= 0 {
		d.Settings.DefaultCheckers = def.DefaultCheckers
	}
	if d.Settings.MaxHistory <= 0 {
		d.Settings.MaxHistory = def.MaxHistory
	}
	if d.Settings.Theme != "light" && d.Settings.Theme != "dark" && d.Settings.Theme != "system" {
		d.Settings.Theme = def.Theme
	}
	if d.SyncGroups == nil {
		d.SyncGroups = []model.SyncGroup{}
	}
	for i := range d.SyncGroups {
		if d.SyncGroups[i].Folders == nil {
			d.SyncGroups[i].Folders = []model.FolderMapping{}
		}
		if d.SyncGroups[i].Excludes == nil {
			d.SyncGroups[i].Excludes = []string{}
		}
		if d.SyncGroups[i].Includes == nil {
			d.SyncGroups[i].Includes = []string{}
		}
	}
	if d.Presets == nil {
		d.Presets = []model.Preset{}
	}
	if d.History == nil {
		d.History = []model.HistoryEntry{}
	}
	return d
}

// FilePath trả về đường dẫn tuyệt đối đến file rclone-easy.json.
func (s *Store) FilePath() string {
	return s.filePath
}

// Snapshot trả về bản sao sâu của toàn bộ dữ liệu hiện tại.
func (s *Store) Snapshot() model.AppData {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneValue(s.data)
}

func cloneValue[T any](v T) T {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}

func (s *Store) saveLocked() error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s.data); err != nil {
		return fmt.Errorf("không thể mã hóa JSON: %w", err)
	}

	tmpPath := s.filePath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("không thể tạo file tạm %s: %w", tmpPath, err)
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("không thể ghi file tạm %s: %w", tmpPath, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("không thể đồng bộ đĩa cho %s: %w", tmpPath, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("không thể đóng file tạm %s: %w", tmpPath, err)
	}

	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := os.Rename(tmpPath, s.filePath); err == nil {
			return nil
		} else {
			renameErr = err
			time.Sleep(50 * time.Millisecond)
		}
	}
	_ = os.Remove(tmpPath)
	return fmt.Errorf("không thể thay thế file dữ liệu %s: %w", s.filePath, renameErr)
}

func NewID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%s", prefix, hex.EncodeToString(b[:]))
}

func nowISO() string {
	return time.Now().Format(time.RFC3339)
}

// TruncateTail cắt chuỗi log để giữ phần cuối, đảm bảo không cắt gãy ký tự UTF-8.
func TruncateTail(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := len(s) - maxBytes
	for cut < len(s) && (s[cut]&0xC0) == 0x80 {
		cut++
	}
	if idx := strings.IndexByte(s[cut:], '\n'); idx >= 0 && idx < 200 {
		cut += idx + 1
	}
	return "...(đã rút gọn phần đầu log)...\n" + s[cut:]
}

func (s *Store) GetSettings() model.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.Settings
}

func (s *Store) UpdateSettings(st model.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	def := model.DefaultSettings()
	st.RclonePath = strings.TrimSpace(st.RclonePath)
	if st.DefaultTransfers <= 0 {
		st.DefaultTransfers = def.DefaultTransfers
	}
	if st.DefaultCheckers <= 0 {
		st.DefaultCheckers = def.DefaultCheckers
	}
	if st.MaxHistory <= 0 {
		st.MaxHistory = def.MaxHistory
	}
	if st.Theme != "light" && st.Theme != "dark" && st.Theme != "system" {
		st.Theme = def.Theme
	}

	s.data.Settings = st
	if len(s.data.History) > st.MaxHistory {
		s.data.History = s.data.History[:st.MaxHistory]
	}
	return s.saveLocked()
}

// ListSyncGroups trả về danh sách các bộ đồng bộ nhiều thư mục.
func (s *Store) ListSyncGroups() []model.SyncGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneValue(s.data.SyncGroups)
}

// GetSyncGroup tìm bộ đồng bộ theo ID hoặc theo tên (không phân biệt hoa thường).
func (s *Store) GetSyncGroup(idOrName string) (model.SyncGroup, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	needle := strings.TrimSpace(idOrName)
	for _, g := range s.data.SyncGroups {
		if g.ID == needle || strings.EqualFold(g.Name, needle) {
			return cloneValue(g), true
		}
	}
	return model.SyncGroup{}, false
}

// SaveSyncGroup thêm mới hoặc cập nhật một bộ đồng bộ nhiều thư mục.
func (s *Store) SaveSyncGroup(g model.SyncGroup) (model.SyncGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		return model.SyncGroup{}, errors.New("tên bộ đồng bộ không được để trống")
	}
	if g.Folders == nil {
		g.Folders = []model.FolderMapping{}
	}
	if g.Excludes == nil {
		g.Excludes = []string{}
	}
	if g.Includes == nil {
		g.Includes = []string{}
	}
	for i := range g.Folders {
		if strings.TrimSpace(g.Folders[i].ID) == "" {
			g.Folders[i].ID = NewID("fld")
		}
		g.Folders[i].LocalPath = strings.TrimSpace(g.Folders[i].LocalPath)
		g.Folders[i].RemoteSubpath = strings.TrimSpace(g.Folders[i].RemoteSubpath)
		g.Folders[i].Note = strings.TrimSpace(g.Folders[i].Note)
	}
	if g.Transfers <= 0 {
		g.Transfers = s.data.Settings.DefaultTransfers
	}
	if g.Checkers <= 0 {
		g.Checkers = s.data.Settings.DefaultCheckers
	}
	if g.Mode == "" {
		g.Mode = "copy"
	}

	ts := nowISO()
	if strings.TrimSpace(g.ID) == "" {
		g.ID = NewID("grp")
		g.CreatedAt = ts
		g.UpdatedAt = ts
		s.data.SyncGroups = append(s.data.SyncGroups, g)
	} else {
		found := false
		for i := range s.data.SyncGroups {
			if s.data.SyncGroups[i].ID == g.ID {
				g.CreatedAt = s.data.SyncGroups[i].CreatedAt
				if g.CreatedAt == "" {
					g.CreatedAt = ts
				}
				g.LastRunAt = s.data.SyncGroups[i].LastRunAt
				g.RunCount = s.data.SyncGroups[i].RunCount
				g.UpdatedAt = ts
				s.data.SyncGroups[i] = g
				found = true
				break
			}
		}
		if !found {
			if g.CreatedAt == "" {
				g.CreatedAt = ts
			}
			g.UpdatedAt = ts
			s.data.SyncGroups = append(s.data.SyncGroups, g)
		}
	}

	if err := s.saveLocked(); err != nil {
		return model.SyncGroup{}, err
	}
	return cloneValue(g), nil
}

// DeleteSyncGroup xóa bộ đồng bộ theo ID.
func (s *Store) DeleteSyncGroup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, g := range s.data.SyncGroups {
		if g.ID == id {
			s.data.SyncGroups = append(s.data.SyncGroups[:i], s.data.SyncGroups[i+1:]...)
			return s.saveLocked()
		}
	}
	return errors.New("không tìm thấy bộ đồng bộ")
}

// TouchSyncGroupRun cập nhật thời điểm chạy gần nhất và số lần chạy của bộ đồng bộ.
func (s *Store) TouchSyncGroupRun(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.SyncGroups {
		if s.data.SyncGroups[i].ID == id {
			s.data.SyncGroups[i].LastRunAt = nowISO()
			s.data.SyncGroups[i].RunCount++
			return s.saveLocked()
		}
	}
	return nil
}

// ListPresets trả về danh sách các mẫu tác vụ đơn lẻ.
func (s *Store) ListPresets() []model.Preset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneValue(s.data.Presets)
}

// GetPreset tìm mẫu theo ID hoặc tên (không phân biệt hoa thường).
func (s *Store) GetPreset(idOrName string) (model.Preset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	needle := strings.TrimSpace(idOrName)
	for _, p := range s.data.Presets {
		if p.ID == needle || strings.EqualFold(p.Name, needle) {
			return cloneValue(p), true
		}
	}
	return model.Preset{}, false
}

// SavePreset thêm mới hoặc cập nhật mẫu tác vụ đơn lẻ.
func (s *Store) SavePreset(p model.Preset) (model.Preset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return model.Preset{}, errors.New("tên mẫu không được để trống")
	}
	if p.Config.Excludes == nil {
		p.Config.Excludes = []string{}
	}
	if p.Config.Includes == nil {
		p.Config.Includes = []string{}
	}

	ts := nowISO()
	if strings.TrimSpace(p.ID) == "" {
		p.ID = NewID("pre")
		p.CreatedAt = ts
		p.UpdatedAt = ts
		s.data.Presets = append(s.data.Presets, p)
	} else {
		found := false
		for i := range s.data.Presets {
			if s.data.Presets[i].ID == p.ID {
				p.CreatedAt = s.data.Presets[i].CreatedAt
				if p.CreatedAt == "" {
					p.CreatedAt = ts
				}
				p.LastRunAt = s.data.Presets[i].LastRunAt
				p.RunCount = s.data.Presets[i].RunCount
				p.UpdatedAt = ts
				s.data.Presets[i] = p
				found = true
				break
			}
		}
		if !found {
			if p.CreatedAt == "" {
				p.CreatedAt = ts
			}
			p.UpdatedAt = ts
			s.data.Presets = append(s.data.Presets, p)
		}
	}

	if err := s.saveLocked(); err != nil {
		return model.Preset{}, err
	}
	return cloneValue(p), nil
}

// DeletePreset xóa mẫu tác vụ đơn lẻ theo ID.
func (s *Store) DeletePreset(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.data.Presets {
		if p.ID == id {
			s.data.Presets = append(s.data.Presets[:i], s.data.Presets[i+1:]...)
			return s.saveLocked()
		}
	}
	return errors.New("không tìm thấy mẫu tác vụ")
}

// TouchPresetRun cập nhật số lần chạy và thời điểm chạy gần nhất của mẫu đơn lẻ.
func (s *Store) TouchPresetRun(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Presets {
		if s.data.Presets[i].ID == id {
			s.data.Presets[i].LastRunAt = nowISO()
			s.data.Presets[i].RunCount++
			return s.saveLocked()
		}
	}
	return nil
}

// ListHistory trả về lịch sử chạy (mới nhất đứng đầu).
func (s *Store) ListHistory() []model.HistoryEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneValue(s.data.History)
}

// GetHistory tìm một mục lịch sử theo ID.
func (s *Store) GetHistory(id string) (model.HistoryEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range s.data.History {
		if h.ID == id {
			return cloneValue(h), true
		}
	}
	return model.HistoryEntry{}, false
}

func truncateHistoryLogs(h model.HistoryEntry) model.HistoryEntry {
	h.LogTail = TruncateTail(h.LogTail, maxSingleLogBytes)
	if len(h.Items) > 0 {
		items := make([]model.HistoryItemResult, len(h.Items))
		copy(items, h.Items)
		for i := range items {
			items[i].LogTail = TruncateTail(items[i].LogTail, maxItemLogBytes)
		}
		h.Items = items
	}
	return h
}

// AddHistory chèn mục lịch sử mới lên đầu và tự động cắt theo Settings.MaxHistory.
func (s *Store) AddHistory(h model.HistoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(h.ID) == "" {
		h.ID = NewID("his")
	}
	h = truncateHistoryLogs(cloneValue(h))
	s.data.History = append([]model.HistoryEntry{h}, s.data.History...)
	maxHist := s.data.Settings.MaxHistory
	if maxHist <= 0 {
		maxHist = model.DefaultSettings().MaxHistory
	}
	if len(s.data.History) > maxHist {
		s.data.History = s.data.History[:maxHist]
	}
	return s.saveLocked()
}

// UpdateHistory cập nhật bản ghi lịch sử hiện có.
func (s *Store) UpdateHistory(h model.HistoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h = truncateHistoryLogs(cloneValue(h))
	for i := range s.data.History {
		if s.data.History[i].ID == h.ID {
			s.data.History[i] = h
			return s.saveLocked()
		}
	}
	return errors.New("không tìm thấy bản ghi lịch sử")
}

// DeleteHistory xóa 1 bản ghi lịch sử theo ID.
func (s *Store) DeleteHistory(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, h := range s.data.History {
		if h.ID == id {
			s.data.History = append(s.data.History[:i], s.data.History[i+1:]...)
			return s.saveLocked()
		}
	}
	return errors.New("không tìm thấy bản ghi lịch sử")
}

// ClearHistory xóa toàn bộ lịch sử chạy.
func (s *Store) ClearHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.History = []model.HistoryEntry{}
	return s.saveLocked()
}
