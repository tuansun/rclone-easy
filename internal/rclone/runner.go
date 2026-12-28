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
	maxLiveLogLines = 300
	maxScanToken    = 256 * 1024
)

// Event là sự kiện phát qua SSE cho giao diện thời gian thực.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// RemoteDirResult chứa kết quả duyệt thư mục Cloud (kèm thông báo nhẹ khi thư mục chưa tồn tại/kho trống).
type RemoteDirResult struct {
	Remote string   `json:"remote"`
	Path   string   `json:"path"`
	Dirs   []string `json:"dirs"`
	Notice string   `json:"notice,omitempty"`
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
			// WinGet thường giải nén vào Packages\Rclone.Rclone*\rclone-v...\rclone.exe mà chưa kịp nạp vào PATH của tiến trình đang mở.
			if matches, err := filepath.Glob(filepath.Join(localApp, "Microsoft", "WinGet", "Packages", "Rclone.Rclone*", "*", "rclone.exe")); err == nil {
				candidates = append(candidates, matches...)
			}
			if matches, err := filepath.Glob(filepath.Join(localApp, "Microsoft", "WinGet", "Packages", "Rclone.Rclone*", "rclone.exe")); err == nil {
				candidates = append(candidates, matches...)
			}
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

func parseLsfDirs(raw string) []string {
	dirs := []string{}
	for _, line := range strings.Split(raw, "\n") {
		d := strings.TrimSpace(line)
		d = strings.TrimSuffix(d, "/")
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i]) < strings.ToLower(dirs[j])
	})
	return dirs
}

func parseLsdDirs(raw string) []string {
	dirs := []string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 5 {
			// Định dạng `rclone lsd`: <size> <date> <time> <count> <name...>
			idx := strings.Index(line, fields[3])
			if idx >= 0 {
				name := strings.TrimSpace(line[idx+len(fields[3]):])
				if name != "" {
					dirs = append(dirs, name)
				}
			}
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i]) < strings.ToLower(dirs[j])
	})
	return dirs
}

func isRemoteDirNotFound(err error, stderr string) bool {
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "directory not found") ||
		strings.Contains(lower, "object not found") ||
		strings.Contains(lower, "doesn't exist") ||
		strings.Contains(lower, "not found") {
		return true
	}
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 3
}

func friendlyRemoteBrowseError(target, stderr string, err error) error {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = err.Error()
	}
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "invalid_grant") || strings.Contains(lower, "token has been expired") || strings.Contains(lower, "empty token") {
		return fmt.Errorf("phiên đăng nhập Google Drive đã hết hạn hoặc chưa hợp lệ. Hãy vào Cài đặt & Remote để kết nối lại (%s)", msg)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("hết thời gian chờ khi kết nối tới %s (35s). Vui lòng kiểm tra mạng hoặc thử lại", target)
	}
	return fmt.Errorf("không thể duyệt thư mục trên %s: %s", target, msg)
}

// ListRemoteDirs liệt kê thư mục con trên remote, xử lý nhẹ nhàng kho trống / thư mục chưa tạo / cảnh báo crypt.
func ListRemoteDirs(ctx context.Context, rclonePath, remote, subpath string) (RemoteDirResult, error) {
	if strings.TrimSpace(rclonePath) == "" {
		return RemoteDirResult{}, errors.New("chưa tìm thấy rclone")
	}
	normRemote := NormalizeRemoteName(remote)
	normPath := JoinRemotePath(subpath)
	target, err := FormatEndpoint(model.Endpoint{Type: "remote", Remote: normRemote, Path: normPath})
	if err != nil {
		return RemoteDirResult{}, err
	}

	callCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	cmd := exec.CommandContext(callCtx, rclonePath, "lsf", "--dirs-only", "--format", "p", "--max-depth", "1", target)
	platform.ConfigureHiddenCmd(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	dirs := parseLsfDirs(stdout.String())
	errText := strings.TrimSpace(stderr.String())

	if runErr == nil {
		res := RemoteDirResult{Remote: normRemote, Path: normPath, Dirs: dirs}
		if len(dirs) == 0 && normPath == "" {
			res.Notice = "Kho trên Cloud hiện đang trống. Bạn có thể tạo thư mục mới hoặc chọn dùng ngay thư mục gốc."
		}
		return res, nil
	}

	// Nếu có kết quả từng phần (vd: có file lạ chưa mã hóa gây cảnh báo stderr trên remote crypt) vẫn trả về danh sách hợp lệ.
	if len(dirs) > 0 {
		return RemoteDirResult{
			Remote: normRemote,
			Path:   normPath,
			Dirs:   dirs,
			Notice: "Một số mục trên Cloud trả cảnh báo khi quét (vẫn hiển thị các thư mục đọc được).",
		}, nil
	}

	if isRemoteDirNotFound(runErr, errText) {
		if normPath != "" {
			rootRes, rootErr := ListRemoteDirs(ctx, rclonePath, normRemote, "")
			if rootErr == nil {
				rootRes.Notice = fmt.Sprintf("Thư mục %q chưa có trên Cloud (sẽ tự tạo khi đồng bộ). Đang hiển thị thư mục gốc.", normPath)
				return rootRes, nil
			}
		}
		return RemoteDirResult{
			Remote: normRemote,
			Path:   "",
			Dirs:   []string{},
			Notice: "Kho mã hóa trên Cloud hiện đang trống. Bạn có thể tạo thư mục mới hoặc chọn dùng ngay thư mục gốc.",
		}, nil
	}

	// Dự phòng bằng `rclone lsd` nếu `lsf` không tương thích cờ.
	if strings.Contains(strings.ToLower(errText), "unknown flag") || strings.Contains(strings.ToLower(errText), "unknown command") {
		lsdCtx, lsdCancel := context.WithTimeout(ctx, 25*time.Second)
		defer lsdCancel()
		cmd2 := exec.CommandContext(lsdCtx, rclonePath, "lsd", target)
		platform.ConfigureHiddenCmd(cmd2)
		var out2, err2 bytes.Buffer
		cmd2.Stdout = &out2
		cmd2.Stderr = &err2
		if e2 := cmd2.Run(); e2 == nil {
			return RemoteDirResult{Remote: normRemote, Path: normPath, Dirs: parseLsdDirs(out2.String())}, nil
		}
	}

	return RemoteDirResult{}, friendlyRemoteBrowseError(target, errText, runErr)
}

// ConnectGDriveRequest chứa thông tin kết nối remote Google Drive (hỗ trợ Client ID & Secret riêng).
type ConnectGDriveRequest struct {
	Name         string `json:"name"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// ConnectGoogleDrive chạy `rclone config create <name> drive` để mở thẳng OAuth Google trên trình duyệt (bỏ qua 12 câu hỏi CLI).
// Nếu cung cấp Client ID & Client Secret riêng, Secret tuyệt đối không ghi log, không lưu vào rclone-easy.json và được xóa khỏi thông báo lỗi.
func ConnectGoogleDrive(ctx context.Context, rclonePath string, req ConnectGDriveRequest) (string, error) {
	if strings.TrimSpace(rclonePath) == "" {
		return "", errors.New("chưa tìm thấy rclone trên máy")
	}
	name := strings.TrimSuffix(strings.TrimSpace(req.Name), ":")
	if name == "" {
		name = "gdrive"
	}
	if !cryptNameRe.MatchString(name) {
		return "", errors.New("tên remote Google Drive chỉ nên gồm chữ cái, số, gạch dưới (_), gạch ngang (-) hoặc dấu chấm (.)")
	}

	clientID := strings.TrimSpace(req.ClientID)
	clientSecret := strings.TrimSpace(req.ClientSecret)
	if (clientID == "") != (clientSecret == "") {
		return "", errors.New("nếu dùng Client ID riêng, vui lòng nhập đầy đủ cả Client ID và Client Secret (hoặc để trống cả hai để dùng mặc định của rclone)")
	}

	args := []string{"config", "create", name, "drive"}
	if clientID != "" && clientSecret != "" {
		args = append(args, "client_id="+clientID, "client_secret="+clientSecret)
	}

	callCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(callCtx, rclonePath, args...)
	platform.ConfigureHiddenCmd(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("hết thời gian chờ đăng nhập Google Drive (3 phút). Vui lòng bấm kết nối lại và xác nhận trên trình duyệt")
		}
		if errors.Is(callCtx.Err(), context.Canceled) {
			return "", errors.New("đã hủy kết nối Google Drive")
		}
		msg := strings.TrimSpace(string(out))
		if clientSecret != "" {
			msg = strings.ReplaceAll(msg, clientSecret, "***")
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("không thể kết nối Google Drive %q: %s", name, msg)
	}
	return NormalizeRemoteName(name), nil
}

// MakeRemoteDir tạo mới thư mục con trên remote (dùng trong hộp thoại Duyệt Cloud).
func MakeRemoteDir(ctx context.Context, rclonePath, remote, subpath string) error {
	if strings.TrimSpace(rclonePath) == "" {
		return errors.New("chưa tìm thấy rclone")
	}
	cleanSub, err := normalizeSubpath(subpath)
	if err != nil || cleanSub == "" {
		return errors.New("vui lòng nhập tên thư mục hợp lệ trên Cloud")
	}
	target, err := FormatEndpoint(model.Endpoint{Type: "remote", Remote: remote, Path: cleanSub})
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(callCtx, rclonePath, "mkdir", target)
	platform.ConfigureHiddenCmd(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("không thể tạo thư mục %s: %s", target, msg)
	}
	return nil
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

	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(callCtx, rclonePath, args...)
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

	// Best-effort tạo sẵn thư mục gốc mã hóa trên Google Drive để nút Duyệt Cloud dùng được ngay.
	mkCtx, mkCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer mkCancel()
	mkCmd := exec.CommandContext(mkCtx, rclonePath, "mkdir", name+":")
	platform.ConfigureHiddenCmd(mkCmd)
	_ = mkCmd.Run()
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
	var batchLines []string
	var lastProgAt time.Time
	lastErrLine := ""

	flushBatchLocked := func() {
		if len(batchLines) == 0 {
			return
		}
		out := make([]string, len(batchLines))
		copy(out, batchLines)
		batchLines = batchLines[:0]
		m.mu.Lock()
		for _, line := range out {
			m.appendLogLocked(line)
		}
		m.broadcastLocked(Event{Type: "job_logs", Data: map[string]any{"lines": out}})
		m.mu.Unlock()
	}

	flushStop := make(chan struct{})
	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-flushStop:
				logMu.Lock()
				flushBatchLocked()
				logMu.Unlock()
				return
			case <-ticker.C:
				logMu.Lock()
				flushBatchLocked()
				logMu.Unlock()
			}
		}
	}()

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
				now := time.Now()
				shouldEmit := false
				logMu.Lock()
				if lastProgAt.IsZero() || prog.Percent >= 100 || now.Sub(lastProgAt) >= 250*time.Millisecond {
					lastProgAt = now
					shouldEmit = true
				}
				logMu.Unlock()

				m.mu.Lock()
				m.state.Progress = &prog
				if shouldEmit {
					m.broadcastLocked(Event{Type: "job_progress", Data: prog})
				}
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
			batchLines = append(batchLines, display)
			if len(batchLines) >= 25 {
				flushBatchLocked()
			}
			logMu.Unlock()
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
	close(flushStop)
	<-flushDone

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
