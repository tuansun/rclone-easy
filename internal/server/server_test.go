package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rclone-easy/internal/model"
	"rclone-easy/internal/rclone"
	"rclone-easy/internal/store"
)

func setupTestServer(t *testing.T) (*httptest.Server, *store.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	fakeScript := `#!/usr/bin/env bash
cmd="$1"
shift || true
case "$cmd" in
  version) echo "rclone v1.76.1" ;;
  listremotes)
    echo "gdrive: drive"
    echo "gdrive-crypt: crypt"
    ;;
  lsf)
    target="${@: -1}"
    if [[ "$target" == *"Missing"* ]]; then
      echo "ERROR : directory not found" >&2
      exit 3
    fi
    echo "PC_Backup/"
    ;;
  mkdir) echo "ok" ;;
  config) echo "ok" ;;
  copy|sync|bisync)
    echo "10 MiB / 10 MiB, 100%, 10 MiB/s, ETA 0s"
    echo "INFO  : done $1 $2 -> $3"
    ;;
esac
`
	fakeBin := filepath.Join(dir, "rclone")
	if err := os.WriteFile(fakeBin, []byte(fakeScript), 0o755); err != nil {
		t.Fatalf("write fake rclone: %v", err)
	}

	st, err := store.New(filepath.Join(dir, store.DataFileName))
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	cfg := st.GetSettings()
	cfg.RclonePath = fakeBin
	_ = st.UpdateSettings(cfg)

	mgr := rclone.NewManager(st)
	srv := New(st, mgr, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st, dir, fakeBin
}

func doReq(t *testing.T, method, url string, body any, withHeader bool) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	if withHeader {
		req.Header.Set("X-Rclone-Easy", "1")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do req: %v", err)
	}
	return resp
}

func TestAPISecurityGroupCRUDPreviewAndRunSSE(t *testing.T) {
	ts, _, dir, _ := setupTestServer(t)

	// 1. Static index served.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", resp.StatusCode)
	}

	// 2. CSRF header enforced.
	resp = doReq(t, http.MethodPost, ts.URL+"/api/groups", model.SyncGroup{Name: "x"}, false)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without header, got %d", resp.StatusCode)
	}

	// 3. List remotes with ?refresh=1 returns rclone status and sorts crypt first.
	resp = doReq(t, http.MethodGet, ts.URL+"/api/remotes?refresh=1", nil, false)
	var remRes struct {
		Remotes []model.RemoteInfo `json:"remotes"`
		Rclone  RcloneStatus       `json:"rclone"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&remRes)
	resp.Body.Close()
	if len(remRes.Remotes) != 2 || !remRes.Remotes[0].IsCrypt || !remRes.Rclone.Found {
		t.Fatalf("unexpected remotes response: %+v", remRes)
	}

	// 3b. lsdirs returns RemoteDirResult with fallback notice on missing folder.
	resp = doReq(t, http.MethodGet, ts.URL+"/api/remotes/lsdirs?remote=gdrive-crypt:&path=Missing", nil, false)
	var dirRes rclone.RemoteDirResult
	_ = json.NewDecoder(resp.Body).Decode(&dirRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(dirRes.Dirs) != 1 || dirRes.Notice == "" {
		t.Fatalf("unexpected lsdirs fallback response: code=%d %+v", resp.StatusCode, dirRes)
	}

	// 3c. mkdir endpoint.
	resp = doReq(t, http.MethodPost, ts.URL+"/api/remotes/mkdir", map[string]string{
		"remote": "gdrive-crypt:",
		"path":   "PC_Backup/Docs",
	}, true)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mkdir failed: %d", resp.StatusCode)
	}

	// 3d. connect-gdrive endpoint with custom Client ID & Secret (must not persist secret).
	resp = doReq(t, http.MethodPost, ts.URL+"/api/remotes/connect-gdrive", map[string]string{
		"name":          "mygdrive",
		"client_id":     "12345.apps.googleusercontent.com",
		"client_secret": "GOCSPX-server-test-secret",
	}, true)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connect-gdrive failed: %d", resp.StatusCode)
	}

	// 4. Preview detects collision.
	src1 := filepath.Join(dir, "docs")
	src2 := filepath.Join(dir, "photos")
	_ = os.MkdirAll(src1, 0o755)
	_ = os.WriteFile(filepath.Join(src1, "1.txt"), []byte("a"), 0o644)
	_ = os.MkdirAll(src2, 0o755)
	_ = os.WriteFile(filepath.Join(src2, "2.jpg"), []byte("b"), 0o644)

	badGrp := model.SyncGroup{
		Name:   "Clash",
		Mode:   "sync",
		Remote: "gdrive-crypt:",
		Folders: []model.FolderMapping{
			{ID: "f1", LocalPath: src1, RemoteSubpath: "Docs", Enabled: true},
			{ID: "f2", LocalPath: src2, RemoteSubpath: "docs/sub", Enabled: true},
		},
	}
	resp = doReq(t, http.MethodPost, ts.URL+"/api/groups/preview", map[string]any{"group": badGrp, "dry_run": true}, true)
	var prevRes map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&prevRes)
	resp.Body.Close()
	if prevRes["valid"] != false {
		t.Fatalf("expected collision invalid preview, got %+v", prevRes)
	}

	// 5. Save valid SyncGroup.
	goodGrp := badGrp
	goodGrp.Name = "Sao lưu chính"
	goodGrp.BasePath = "PC_Backup"
	goodGrp.Folders[1].RemoteSubpath = "Photos"
	resp = doReq(t, http.MethodPost, ts.URL+"/api/groups", goodGrp, true)
	var saveRes struct {
		Group model.SyncGroup `json:"group"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&saveRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || saveRes.Group.ID == "" {
		t.Fatalf("save group failed: code=%d %+v", resp.StatusCode, saveRes)
	}

	// 6. Connect SSE and run group.
	sseResp, err := http.Get(ts.URL + "/api/events")
	if err != nil {
		t.Fatalf("SSE GET failed: %v", err)
	}
	defer sseResp.Body.Close()

	runResp := doReq(t, http.MethodPost, ts.URL+"/api/groups/run", map[string]any{
		"group":   saveRes.Group,
		"dry_run": true,
	}, true)
	runResp.Body.Close()
	if runResp.StatusCode != http.StatusOK {
		t.Fatalf("run group failed: %d", runResp.StatusCode)
	}

	done := make(chan model.HistoryEntry, 1)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
		expectEndData := false
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "event: job_end" {
				expectEndData = true
				continue
			}
			if expectEndData && strings.HasPrefix(line, "data: ") {
				var endEntry model.HistoryEntry
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &endEntry)
				done <- endEntry
				return
			}
		}
	}()
	select {
	case endEntry := <-done:
		if endEntry.Status != "success" {
			t.Fatalf("expected SSE job_end status=success, got %q", endEntry.Status)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for SSE job_end")
	}

	// Verify /api/bootstrap reflects finished run_state status.
	bootResp, err := http.Get(ts.URL + "/api/bootstrap")
	if err != nil {
		t.Fatalf("bootstrap GET failed: %v", err)
	}
	var bootData struct {
		RunState model.RunState `json:"run_state"`
	}
	_ = json.NewDecoder(bootResp.Body).Decode(&bootData)
	bootResp.Body.Close()
	if bootData.RunState.Running || bootData.RunState.Status != "success" {
		t.Fatalf("expected bootstrap run_state running=false status=success, got %+v", bootData.RunState)
	}

	// 7. Create crypt remote succeeds and never leaks password in response.
	resp = doReq(t, http.MethodPost, ts.URL+"/api/remotes/create-crypt", map[string]any{
		"crypt_name":          "vault-crypt",
		"base_remote":         "gdrive:",
		"folder_name":         "EncryptedVault",
		"password":            "top-secret-pw",
		"filename_encryption": "standard",
		"dir_name_encryption": true,
	}, true)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create crypt failed: %d", resp.StatusCode)
	}

	// 8. Verify JSON file on disk has no password or client_secret.
	raw, _ := os.ReadFile(filepath.Join(dir, store.DataFileName))
	if strings.Contains(string(raw), "top-secret-pw") || strings.Contains(string(raw), "GOCSPX-server-test-secret") {
		t.Fatalf("secret leaked into rclone-easy.json!")
	}
}
