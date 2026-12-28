package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"rclone-easy/internal/model"
	"rclone-easy/internal/platform"
	"rclone-easy/internal/rclone"
	"rclone-easy/internal/server"
	"rclone-easy/internal/store"
)

func main() {
	// Xử lý nhanh các lệnh CLI replay trước khi mở giao diện GUI.
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "list", "sync-group", "run":
			os.Exit(runCLI(os.Args[1], os.Args[2:]))
		}
	}

	dataDir := flag.String("data-dir", "", "Thư mục lưu file rclone-easy.json (mặc định: cùng thư mục với file .exe)")
	port := flag.Int("port", 0, "Cổng loopback cố định (0 = tự chọn)")
	preferBrowser := flag.Bool("browser", false, "Mở bằng trình duyệt mặc định thay vì cửa sổ Edge --app")
	noOpen := flag.Bool("no-open", false, "Không tự động mở cửa sổ giao diện")
	noAutoExit := flag.Bool("no-auto-exit", false, "Không tự thoát khi đóng cửa sổ giao diện")
	flag.Parse()

	dataFile, err := store.ResolveDataFilePath(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Lỗi xác định đường dẫn dữ liệu: %v\n", err)
		os.Exit(1)
	}
	st, err := store.New(dataFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Lỗi khởi tạo rclone-easy.json: %v\n", err)
		os.Exit(1)
	}

	appDir := filepath.Dir(dataFile)
	lockPath := singleInstanceLockPath(appDir)

	// Kiểm tra single-instance: nếu đã có tiến trình đang chạy và phản hồi /api/ping thì mở lại cửa sổ đó.
	if *port == 0 {
		if existingURL := probeExistingInstance(lockPath); existingURL != "" {
			if !*noOpen {
				_ = platform.OpenAppWindow(existingURL, *preferBrowser)
			}
			return
		}
	}

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Không thể mở cổng nội bộ %s: %v\n", addr, err)
		os.Exit(1)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d", ln.Addr().(*net.TCPAddr).Port)
	_ = os.WriteFile(lockPath, []byte(url), 0o600)
	defer os.Remove(lockPath)

	mgr := rclone.NewManager(st)
	stopCh := make(chan struct{}, 1)
	triggerShutdown := func() {
		select {
		case stopCh <- struct{}{}:
		default:
		}
	}
	srv := server.New(st, mgr, triggerShutdown)
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = httpSrv.Serve(ln)
	}()

	if !*noOpen {
		_ = platform.OpenAppWindow(url, *preferBrowser)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	// Auto-exit watchdog: sau khi giao diện đã kết nối SSE ít nhất 1 lần, nếu đóng hết cửa sổ và không có rclone chạy trong 6s -> thoát gọn.
	var watchdogTicker *time.Ticker
	var watchdogC <-chan time.Time
	if !*noOpen && !*noAutoExit {
		watchdogTicker = time.NewTicker(2 * time.Second)
		defer watchdogTicker.Stop()
		watchdogC = watchdogTicker.C
	}

	for {
		select {
		case <-sigCh:
			goto shutdown
		case <-stopCh:
			goto shutdown
		case <-watchdogC:
			active, ever, zeroSince := srv.SSEStats()
			if ever && active <= 0 && !mgr.IsRunning() && !zeroSince.IsZero() && time.Since(zeroSince) > 6*time.Second {
				goto shutdown
			}
		}
	}

shutdown:
	if mgr.IsRunning() {
		_ = mgr.Stop()
		time.Sleep(300 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

func singleInstanceLockPath(appDir string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(appDir))))
	return filepath.Join(os.TempDir(), fmt.Sprintf("rclone-easy-%s.lock", hex.EncodeToString(sum[:6])))
}

func probeExistingInstance(lockPath string) string {
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return ""
	}
	url := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		return ""
	}
	client := http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(url + "/api/ping")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return url
	}
	return ""
}

func runCLI(subcmd string, args []string) int {
	fs := flag.NewFlagSet(subcmd, flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "Thư mục chứa rclone-easy.json")
	dryRun := fs.Bool("dry-run", false, "Chạy thử không thay đổi dữ liệu")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	dataFile, err := store.ResolveDataFilePath(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Lỗi: %v\n", err)
		return 1
	}
	st, err := store.New(dataFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Lỗi: %v\n", err)
		return 1
	}

	switch subcmd {
	case "list":
		fmt.Printf("File dữ liệu: %s\n\n", dataFile)
		groups := st.ListSyncGroups()
		fmt.Printf("=== Bộ đồng bộ nhiều thư mục (%d) ===\n", len(groups))
		for _, g := range groups {
			fmt.Printf("  - %s  [id=%s, mode=%s, đích=%s%s, %d thư mục]\n", g.Name, g.ID, g.Mode, g.Remote, g.BasePath, len(g.Folders))
		}
		presets := st.ListPresets()
		fmt.Printf("\n=== Mẫu đơn lẻ (%d) ===\n", len(presets))
		for _, p := range presets {
			fmt.Printf("  - %s  [id=%s, action=%s]\n", p.Name, p.ID, p.Config.Action)
		}
		hist := st.ListHistory()
		limit := len(hist)
		if limit > 15 {
			limit = 15
		}
		fmt.Printf("\n=== Lịch sử gần nhất (%d/%d) ===\n", limit, len(hist))
		for i := 0; i < limit; i++ {
			h := hist[i]
			name := h.GroupName
			if name == "" {
				name = h.PresetName
			}
			if name == "" && h.Config != nil {
				name = h.Config.Action
			}
			dryTag := ""
			if h.DryRun {
				dryTag = " [DRY-RUN]"
			}
			fmt.Printf("  - [%s] %s%s (%s) — %s\n", h.Status, name, dryTag, h.StartedAt, h.ID)
		}
		return 0

	case "sync-group", "run":
		target := strings.TrimSpace(strings.Join(fs.Args(), " "))
		if target == "" {
			fmt.Fprintf(os.Stderr, "Cách dùng: rclone-easy %s <id-hoặc-tên> [--dry-run] [--data-dir <thư-mục>]\n", subcmd)
			return 2
		}
		rcPath, _, found := rclone.DiscoverRclone(st.GetSettings().RclonePath, filepath.Dir(dataFile))
		if !found {
			fmt.Fprintln(os.Stderr, "Không tìm thấy rclone trên máy tính.")
			return 1
		}

		mgr := rclone.NewManager(st)
		ch, unsub := mgr.Subscribe()
		defer unsub()

		if subcmd == "sync-group" {
			grp, ok := st.GetSyncGroup(target)
			if !ok {
				fmt.Fprintf(os.Stderr, "Không tìm thấy bộ đồng bộ %q trong %s\n", target, dataFile)
				return 1
			}
			if _, err := mgr.StartGroup(rcPath, grp, nil, *dryRun); err != nil {
				fmt.Fprintf(os.Stderr, "Lỗi khởi chạy: %v\n", err)
				return 1
			}
		} else {
			p, ok := st.GetPreset(target)
			if !ok {
				fmt.Fprintf(os.Stderr, "Không tìm thấy mẫu đơn lẻ %q trong %s\n", target, dataFile)
				return 1
			}
			if _, err := mgr.StartSingle(rcPath, p.Config, *dryRun, p.ID, p.Name); err != nil {
				fmt.Fprintf(os.Stderr, "Lỗi khởi chạy: %v\n", err)
				return 1
			}
		}

		for ev := range ch {
			switch ev.Type {
			case "job_log":
				if m, ok := ev.Data.(map[string]string); ok {
					fmt.Println(m["line"])
				}
			case "job_logs":
				if m, ok := ev.Data.(map[string]any); ok {
					if lines, ok := m["lines"].([]string); ok {
						for _, line := range lines {
							fmt.Println(line)
						}
					}
				}
			case "job_progress":
				if p, ok := ev.Data.(model.ProgressInfo); ok {
					fmt.Printf("\r[Tiến độ] %s %s          ", p.Transferred, p.Speed)
				}
			case "job_end":
				if res, ok := ev.Data.(model.HistoryEntry); ok {
					fmt.Printf("\nKết thúc: %s (thành công %d/%d)\n", res.Status, res.SuccessCount, res.TotalCount)
					if res.Status == "success" {
						return 0
					}
					return 1
				}
			}
		}
	}
	return 0
}
