package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rclone-easy/internal/model"
	"rclone-easy/internal/platform"
	"rclone-easy/internal/rclone"
	"rclone-easy/internal/server/web"
	"rclone-easy/internal/store"
)

// RcloneStatus mô tả trạng thái phát hiện rclone trên máy.
type RcloneStatus struct {
	Found   bool   `json:"found"`
	Path    string `json:"path"`
	Version string `json:"version"`
	OS      string `json:"os"`
}

// Server phục vụ REST API, SSE thời gian thực và giao diện web nhúng.
type Server struct {
	store      *store.Store
	manager    *rclone.Manager
	appDir     string
	onShutdown func()
	mu         sync.RWMutex
	rcStatus   RcloneStatus

	sseClients atomic.Int64
	everHadSSE atomic.Bool
	lastZeroAt atomic.Int64 // UnixNano khi số client SSE về 0
}

// New khởi tạo Server và tự động dò tìm rclone.
func New(s *store.Store, mgr *rclone.Manager, onShutdown func()) *Server {
	appDir := filepath.Dir(s.FilePath())
	srv := &Server{
		store:      s,
		manager:    mgr,
		appDir:     appDir,
		onShutdown: onShutdown,
	}
	srv.RefreshRclone()
	return srv
}

// RefreshRclone dò lại đường dẫn và phiên bản rclone hiện tại.
func (s *Server) RefreshRclone() RcloneStatus {
	st := s.store.GetSettings()
	path, ver, found := rclone.DiscoverRclone(st.RclonePath, s.appDir)
	status := RcloneStatus{
		Found:   found,
		Path:    path,
		Version: ver,
		OS:      runtime.GOOS,
	}
	s.mu.Lock()
	s.rcStatus = status
	s.mu.Unlock()
	return status
}

func (s *Server) getRcloneStatus() RcloneStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rcStatus
}

// SSEStats trả về thông tin kết nối giao diện cho auto-exit watchdog.
func (s *Server) SSEStats() (active int64, everConnected bool, zeroSince time.Time) {
	active = s.sseClients.Load()
	everConnected = s.everHadSSE.Load()
	ns := s.lastZeroAt.Load()
	if ns > 0 {
		zeroSince = time.Unix(0, ns)
	}
	return
}

// Handler trả về http.Handler đầy đủ các route API và static UI.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/ping", s.handlePing)
	mux.HandleFunc("GET /api/bootstrap", s.handleBootstrap)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/export", s.handleExport)

	mux.HandleFunc("GET /api/remotes", s.handleListRemotes)
	mux.HandleFunc("GET /api/remotes/lsdirs", s.handleListRemoteDirs)
	mux.HandleFunc("POST /api/remotes/connect-gdrive", s.handleConnectGDrive)
	mux.HandleFunc("POST /api/remotes/mkdir", s.handleMakeRemoteDir)
	mux.HandleFunc("POST /api/remotes/create-crypt", s.handleCreateCrypt)

	mux.HandleFunc("POST /api/groups", s.handleSaveGroup)
	mux.HandleFunc("PUT /api/groups/{id}", s.handleSaveGroup)
	mux.HandleFunc("DELETE /api/groups/{id}", s.handleDeleteGroup)
	mux.HandleFunc("POST /api/groups/preview", s.handlePreviewGroup)
	mux.HandleFunc("POST /api/groups/run", s.handleRunGroup)
	mux.HandleFunc("POST /api/groups/suggest-subpath", s.handleSuggestSubpath)

	mux.HandleFunc("POST /api/preview", s.handlePreviewSingle)
	mux.HandleFunc("POST /api/run", s.handleRunSingle)
	mux.HandleFunc("POST /api/stop", s.handleStop)

	mux.HandleFunc("POST /api/presets", s.handleSavePreset)
	mux.HandleFunc("PUT /api/presets/{id}", s.handleSavePreset)
	mux.HandleFunc("DELETE /api/presets/{id}", s.handleDeletePreset)

	mux.HandleFunc("DELETE /api/history/{id}", s.handleDeleteHistory)
	mux.HandleFunc("DELETE /api/history", s.handleClearHistory)

	mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	mux.HandleFunc("POST /api/system/pick-folder", s.handlePickFolder)
	mux.HandleFunc("POST /api/system/pick-file", s.handlePickFile)
	mux.HandleFunc("GET /api/fs/list", s.handleListLocalDir)
	mux.HandleFunc("POST /api/system/rclone-config", s.handleOpenRcloneConfig)
	mux.HandleFunc("POST /api/system/reveal-data", s.handleRevealData)
	mux.HandleFunc("POST /api/shutdown", s.handleShutdown)

	// Static UI nhúng qua go:embed.
	fileServer := http.FileServer(http.FS(web.Assets))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(web.Assets, p); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		fileServer.ServeHTTP(w, r)
	}))

	return s.securityMiddleware(mux)
}

func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete {
			if origin := r.Header.Get("Origin"); origin != "" {
				if !strings.HasPrefix(origin, "http://127.0.0.1:") && !strings.HasPrefix(origin, "http://localhost:") {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "nguồn truy cập không được phép"})
					return
				}
			}
			if r.Header.Get("X-Rclone-Easy") != "1" {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "thiếu header xác thực nội bộ X-Rclone-Easy"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	return dec.Decode(dst)
}

func (s *Server) handlePing(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "app": "rclone-easy"})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, _ *http.Request) {
	rc := s.getRcloneStatus()
	if !rc.Found {
		rc = s.RefreshRclone()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data":      s.store.Snapshot(),
		"data_file": s.store.FilePath(),
		"rclone":    rc,
		"run_state": s.manager.State(),
	})
}

func (s *Server) handleExport(w http.ResponseWriter, _ *http.Request) {
	raw, err := os.ReadFile(s.store.FilePath())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="rclone-easy.json"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "không hỗ trợ SSE"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	s.sseClients.Add(1)
	s.everHadSSE.Store(true)
	defer func() {
		if s.sseClients.Add(-1) <= 0 {
			s.lastZeroAt.Store(time.Now().UnixNano())
		}
	}()

	ch, unsub := s.manager.Subscribe()
	defer unsub()

	sendEvent := func(ev rclone.Event) bool {
		b, err := json.Marshal(ev.Data)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !sendEvent(rclone.Event{Type: "state", Data: s.manager.State()}) {
		return
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok || !sendEvent(ev) {
				return
			}
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) ensureRclone(forceRefresh bool) RcloneStatus {
	rc := s.getRcloneStatus()
	if forceRefresh || !rc.Found {
		rc = s.RefreshRclone()
	}
	return rc
}

func (s *Server) handleListRemotes(w http.ResponseWriter, r *http.Request) {
	rc := s.ensureRclone(r.URL.Query().Get("refresh") == "1")
	if !rc.Found {
		writeJSON(w, http.StatusOK, map[string]any{"remotes": []model.RemoteInfo{}, "rclone_found": false, "rclone": rc})
		return
	}
	remotes, err := rclone.ListRemotes(r.Context(), rc.Path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"remotes": remotes, "rclone_found": true, "rclone": rc})
}

func (s *Server) handleListRemoteDirs(w http.ResponseWriter, r *http.Request) {
	rc := s.ensureRclone(false)
	if !rc.Found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chưa tìm thấy rclone trên máy"})
		return
	}
	remote := r.URL.Query().Get("remote")
	path := r.URL.Query().Get("path")
	res, err := rclone.ListRemoteDirs(r.Context(), rc.Path, remote, path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConnectGDrive(w http.ResponseWriter, r *http.Request) {
	rc := s.ensureRclone(true)
	if !rc.Found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chưa tìm thấy rclone trên máy — hãy cài đặt bằng `winget install Rclone.Rclone` hoặc chọn file rclone.exe"})
		return
	}
	var req rclone.ConnectGDriveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dữ liệu không hợp lệ: " + err.Error()})
		return
	}
	createdName, err := rclone.ConnectGoogleDrive(r.Context(), rc.Path, req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	remotes, _ := rclone.ListRemotes(r.Context(), rc.Path)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"created_name": createdName,
		"remotes":      remotes,
		"rclone":       rc,
	})
}

func (s *Server) handleMakeRemoteDir(w http.ResponseWriter, r *http.Request) {
	rc := s.ensureRclone(false)
	if !rc.Found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chưa tìm thấy rclone trên máy"})
		return
	}
	var req struct {
		Remote string `json:"remote"`
		Path   string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dữ liệu không hợp lệ: " + err.Error()})
		return
	}
	if err := rclone.MakeRemoteDir(r.Context(), rc.Path, req.Remote, req.Path); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	parent := ""
	cleaned := rclone.JoinRemotePath(req.Path)
	if idx := strings.LastIndex(cleaned, "/"); idx >= 0 {
		parent = cleaned[:idx]
	}
	res, err := rclone.ListRemoteDirs(r.Context(), rc.Path, req.Remote, parent)
	if err != nil {
		writeJSON(w, http.StatusOK, rclone.RemoteDirResult{
			Remote: rclone.NormalizeRemoteName(req.Remote),
			Path:   parent,
			Dirs:   []string{},
			Notice: "Đã tạo thư mục mới thành công.",
		})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCreateCrypt(w http.ResponseWriter, r *http.Request) {
	rc := s.ensureRclone(false)
	if !rc.Found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chưa tìm thấy rclone trên máy"})
		return
	}
	var req rclone.CreateCryptRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dữ liệu không hợp lệ: " + err.Error()})
		return
	}
	if err := rclone.CreateCryptRemote(r.Context(), rc.Path, req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	remotes, _ := rclone.ListRemotes(r.Context(), rc.Path)
	createdName := rclone.NormalizeRemoteName(strings.TrimSuffix(strings.TrimSpace(req.CryptName), ":"))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"created_name": createdName,
		"remotes":      remotes,
		"rclone":       rc,
	})
}

func (s *Server) handleSaveGroup(w http.ResponseWriter, r *http.Request) {
	var g model.SyncGroup
	if err := decodeJSON(r, &g); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dữ liệu không hợp lệ: " + err.Error()})
		return
	}
	if id := r.PathValue("id"); id != "" {
		g.ID = id
	}
	saved, err := s.store.SaveSyncGroup(g)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"group": saved, "groups": s.store.ListSyncGroups()})
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteSyncGroup(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "groups": s.store.ListSyncGroups()})
}

func (s *Server) handleSuggestSubpath(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LocalPath string   `json:"local_path"`
		Existing  []string `json:"existing"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"subpath": rclone.SuggestRemoteSubpath(req.LocalPath, req.Existing),
	})
}

func (s *Server) handlePreviewGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Group         model.SyncGroup `json:"group"`
		OnlyFolderIDs []string        `json:"only_folder_ids"`
		DryRun        bool            `json:"dry_run"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	stamp := time.Now().Format("20060102_150405")
	plan, err := rclone.BuildGroupPlan(req.Group, req.OnlyFolderIDs, req.DryRun, stamp)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid":    false,
			"error":    err.Error(),
			"commands": []any{},
		})
		return
	}
	commands := make([]map[string]string, 0, len(plan))
	for _, p := range plan {
		commands = append(commands, map[string]string{
			"folder_id":       p.Folder.ID,
			"local_path":      p.Folder.LocalPath,
			"remote_target":   p.RemoteTarget,
			"command_preview": p.CommandPreview,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":     true,
		"dangerous": model.IsDangerousAction(req.Group.Mode),
		"commands":  commands,
	})
}

func (s *Server) handleRunGroup(w http.ResponseWriter, r *http.Request) {
	rc := s.getRcloneStatus()
	if !rc.Found {
		rc = s.RefreshRclone()
	}
	if !rc.Found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chưa tìm thấy rclone.exe — hãy vào tab Cài đặt & Remote để chỉ định hoặc cài đặt rclone"})
		return
	}
	var req struct {
		Group         model.SyncGroup `json:"group"`
		OnlyFolderIDs []string        `json:"only_folder_ids"`
		DryRun        bool            `json:"dry_run"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	entry, err := s.manager.StartGroup(rc.Path, req.Group, req.OnlyFolderIDs, req.DryRun)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry, "run_state": s.manager.State()})
}

func (s *Server) handlePreviewSingle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Config model.JobConfig `json:"config"`
		DryRun bool            `json:"dry_run"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	args, err := rclone.BuildArgs(req.Config, req.DryRun)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid":      false,
			"error":      err.Error(),
			"dangerous":  model.IsDangerousAction(req.Config.Action),
			"needs_dest": model.ActionNeedsDest(req.Config.Action),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":           true,
		"command_preview": rclone.FormatCommandPreview("rclone", args),
		"args":            args,
		"dangerous":       model.IsDangerousAction(req.Config.Action),
		"needs_dest":      model.ActionNeedsDest(req.Config.Action),
		"supports_dryrun": model.ActionSupportsDryRun(req.Config.Action),
	})
}

func (s *Server) handleRunSingle(w http.ResponseWriter, r *http.Request) {
	rc := s.getRcloneStatus()
	if !rc.Found {
		rc = s.RefreshRclone()
	}
	if !rc.Found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chưa tìm thấy rclone.exe — hãy kiểm tra ở tab Cài đặt & Remote"})
		return
	}
	var req struct {
		Config     model.JobConfig `json:"config"`
		DryRun     bool            `json:"dry_run"`
		PresetID   string          `json:"preset_id"`
		PresetName string          `json:"preset_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	entry, err := s.manager.StartSingle(rc.Path, req.Config, req.DryRun, req.PresetID, req.PresetName)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry, "run_state": s.manager.State()})
}

func (s *Server) handleStop(w http.ResponseWriter, _ *http.Request) {
	if err := s.manager.Stop(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSavePreset(w http.ResponseWriter, r *http.Request) {
	var p model.Preset
	if err := decodeJSON(r, &p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if id := r.PathValue("id"); id != "" {
		p.ID = id
	}
	saved, err := s.store.SavePreset(p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preset": saved, "presets": s.store.ListPresets()})
}

func (s *Server) handleDeletePreset(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeletePreset(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "presets": s.store.ListPresets()})
}

func (s *Server) handleDeleteHistory(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteHistory(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "history": s.store.ListHistory()})
}

func (s *Server) handleClearHistory(w http.ResponseWriter, _ *http.Request) {
	if err := s.store.ClearHistory(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "history": []model.HistoryEntry{}})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var st model.Settings
	if err := decodeJSON(r, &st); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.store.UpdateSettings(st); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rc := s.RefreshRclone()
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": s.store.GetSettings(),
		"rclone":   rc,
	})
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title      string `json:"title"`
		InitialDir string `json:"initial_dir"`
	}
	_ = decodeJSON(r, &req)
	if req.Title == "" {
		req.Title = "Chọn thư mục cần đồng bộ"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	path, err := platform.PickFolder(ctx, req.Title, req.InitialDir)
	if err != nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "cancelled": path == ""})
}

func (s *Server) handlePickFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title  string `json:"title"`
		Filter string `json:"filter"`
	}
	_ = decodeJSON(r, &req)
	if req.Title == "" {
		req.Title = "Chọn file rclone.exe"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	path, err := platform.PickFile(ctx, req.Title, req.Filter)
	if err != nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "cancelled": path == ""})
}

func (s *Server) handleListLocalDir(w http.ResponseWriter, r *http.Request) {
	listing, err := platform.ListLocalDir(r.URL.Query().Get("path"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (s *Server) handleOpenRcloneConfig(w http.ResponseWriter, _ *http.Request) {
	rc := s.ensureRclone(false)
	bin := rc.Path
	if bin == "" {
		bin = "rclone"
	}
	if err := platform.OpenRcloneConfig(bin); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRevealData(w http.ResponseWriter, _ *http.Request) {
	if err := platform.RevealInFileManager(s.store.FilePath()); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	if s.onShutdown != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			s.onShutdown()
		}()
	}
}
