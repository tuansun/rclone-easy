<div align="center">

# Rclone Easy `v0.2`

**Đơn giản hóa `rclone` trên Windows 11 — Đồng bộ nhiều thư mục máy tính vào 1 thư mục mã hóa (`crypt`) trên Google Drive, không cần nhớ lệnh.**

*A single-file, zero-dependency portable Windows 11 Fluent GUI for safely syncing multiple local folders into one rclone-encrypted Google Drive vault — with portable JSON config & history.*

[![Release](https://img.shields.io/badge/version-v0.2-0067c0?style=flat-square)](https://github.com/tuansun/rclone-easy/releases/tag/v0.2)
[![Platform](https://img.shields.io/badge/platform-Windows%2011%20(x64)-0078d4?style=flat-square&logo=windows11&logoColor=white)](https://github.com/tuansun/rclone-easy/releases/tag/v0.2)
[![Go](https://img.shields.io/badge/Go-1.24%20(stdlib%20only)-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![Dependencies](https://img.shields.io/badge/dependencies-zero-107c41?style=flat-square)](#tự-biên-dịch-từ-mã-nguồn)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue?style=flat-square)](LICENSE)

[Tải xuống v0.2 (`rclone-easy.exe`)](https://github.com/tuansun/rclone-easy/releases/tag/v0.2) · [Tính năng & Lá chắn an toàn](#5-lá-chắn-bảo-vệ-dữ-liệu) · [Hướng dẫn nhanh](#hướng-dẫn-sử-dụng-nhanh-trên-windows-11) · [Lệnh CLI phụ](#lệnh-cli-phụ-dùng-kèm-windows-task-scheduler)

</div>

---

## Vì sao chúng tôi tạo ra Rclone Easy?

`rclone` cực kỳ mạnh mẽ để mã hóa đầu-cuối (E2E) dữ liệu trước khi đưa lên Google Drive. Nhưng trong thực tế sử dụng hằng ngày trên Windows 11, ai cũng từng gặp những phiền toái này:

- Phải nhớ hàng loạt cờ dễ quên: `--fast-list`, `--backup-dir`, `--dry-run`, `--transfers`, `--exclude`…
- Muốn gom **nhiều thư mục trên máy** (`Tài liệu`, `Hình ảnh`, `Công việc`…) vào **1 thư mục mã hóa (`crypt`) trên Google Drive**, nhưng viết file `.bat`/PowerShell rất dễ gõ sai dấu `/` làm ghi đè hoặc xóa nhầm thư mục anh em.
- Lo nơm nớp mỗi lần chạy `sync`: nhỡ ổ cứng rời chưa cắm hoặc thư mục local bị rỗng thì Drive bị xóa sạch!
- Không lưu lại lịch sử rõ ràng để biết lần trước chạy gì, thư mục nào lỗi để chạy lại đúng thư mục đó.

**Rclone Easy `v0.2`** gói gọn toàn bộ giải pháp vào **1 file duy nhất `rclone-easy.exe`** (~7.2 MB, không cần cài Python, Node.js hay .NET): bấm đúp là mở giao diện **Windows 11 Fluent** tối giản, lưu mọi cấu hình, bộ đồng bộ và lịch sử chạy vào **`rclone-easy.json` ngay cạnh file `.exe`**.

---

## Câu chuyện hợp tác & Tác giả

Dự án này là kết quả của màn phối hợp trực tiếp giữa người dùng có nhu cầu thực tế và AI lập trình:

| Vai trò | Thực hiện | Ghi chú |
|---|---|---|
| **Ý tưởng, định hướng sản phẩm & Chịu trách nhiệm pháp lý** | **[tuansun](https://github.com/tuansun)** | Đề xuất bài toán, tiêu chí an toàn dữ liệu, kiểm thử thực tế trên Windows 11 và chịu trách nhiệm pháp lý đối với phần mềm |
| **Lập trình & Phát triển (Coder / Dev)** | **Antigravity** *(Google DeepMind)* | Thiết kế kiến trúc Go stdlib, giao diện Fluent UI, bộ kiểm tra chống xung đột/bảo vệ `sync`, cơ chế chống treo log lớn, bộ test `-race` và đóng gói `v0.2` |

---

## Đánh giá & lựa chọn kiến trúc: GUI vs Dòng lệnh (CLI)

| Tiêu chí | GUI *(Chọn làm chính)* | Dòng lệnh (CLI / TUI) |
|---|---|---|
| Không cần nhớ lệnh / cờ | Rất tốt — chọn trực quan bằng thẻ chế độ, hộp thoại & checkbox | Phải nhớ `--fast-list`, `--backup-dir`, `--dry-run`, `--exclude`… |
| Ghép nhiều thư mục vào 1 đích `crypt` | Thấy rõ từng cặp `Local → Thư mục con`, tự chặn trùng/lồng nhau | Dễ gõ sai dấu `/` gây đè hoặc xóa nhầm dữ liệu |
| An toàn với `sync` & mã hóa | Cảnh báo nếu chọn nhầm remote thường; chặn khi local rỗng; tự lưu vào `_Archive` | Phải tự lập trình kiểm tra trong script `.bat` / PowerShell |
| Tái sử dụng lịch sử | 1 nút chạy lại, nạp lại form, hoặc **chạy lại riêng thư mục bị lỗi** | Phải tự đọc log & lọc lại thủ công |
| Tự động chạy nền theo lịch | Kết hợp CLI phụ tích hợp sẵn | Rất mạnh (Windows Task Scheduler) |

**Quyết định:** **GUI-first** (mở bằng cửa sổ ứng dụng độc lập Microsoft Edge `--app`, không hiện cửa sổ console đen, fallback Chrome/trình duyệt mặc định), **kèm sẵn 3 lệnh CLI phụ** (`list`, `sync-group`, `run`) đọc chung file `rclone-easy.json` để dễ dàng tự động hóa bằng Task Scheduler khi cần.

---

## Cách Rclone Easy hoạt động

```mermaid
flowchart LR
    A["Nhiều thư mục Local\n(Tài liệu, Ảnh, Công việc…)"] --> B["5 Lá chắn kiểm tra an toàn\n(Chống trùng, Rỗng/Mất ổ, Crypt)"]
    B --> C["rclone (chạy ngầm)\nMã hóa trước khi tải lên"]
    C --> D["1 Remote crypt trên Google Drive\ngdrive-crypt:PC_Backup/<Thư mục con>"]
    C --> E["Lưu trữ an toàn _Archive\n(file cũ / bị xóa khi sync)"]
    B <--> F["rclone-easy.json\n(Portable cạnh file .exe)"]
```

---

## 5 Lá chắn bảo vệ dữ liệu

1. **Tự nhận diện & cảnh báo `crypt`:** remote mã hóa được đưa lên đầu danh sách kèm nhãn xanh **Đã mã hóa (crypt)**; hiện cảnh báo vàng ngay nếu bạn vô tình chọn remote thường chưa mã hóa.
2. **Chống trùng & chống lồng thư mục con:** tự gợi ý tên thư mục con riêng (`_2`, `_3` nếu trùng); chặn để trống tên thư mục con khi đồng bộ nhiều thư mục; chặn trùng tên không phân biệt hoa thường, chặn lồng cha-con (`Docs` vs `Docs/Sub`) và chặn trùng tên thư mục dự trữ `_Archive`.
3. **Chặn `sync` khi local rỗng hoặc mất ổ đĩa:** tự động kiểm tra trước khi gọi `rclone` — nếu thư mục local không tồn tại, ổ rời chưa cắm hoặc thư mục rỗng, ứng dụng sẽ chặn lại thay vì xóa dữ liệu trên Google Drive.
4. **Tự động lưu file cũ vào `_Archive`:** khi dùng chế độ `sync`, rclone chuyển các file bị ghi đè/xóa sang `<remote>:<base>/_Archive/<timestamp>/<subpath>` (vẫn nằm trong vùng mã hóa) qua `--backup-dir`.
5. **Xem trước lệnh & Dry-run bắt buộc dễ tiếp cận:** hiển thị đầy đủ câu lệnh `[1/N]…[N/N]` theo thời gian thực, hỗ trợ **Chạy thử toàn bộ (Dry-run)**, hộp thoại xác nhận trước khi chạy lệnh nguy hiểm (`sync`, `bisync`, `move`, `delete`), nút **Dừng** giữa chừng và nút **Chạy lại riêng thư mục lỗi**.

### Những điểm nổi bật khác
- **Trợ lý tạo Remote mã hóa (`crypt`) ngay trong app:** bọc 1 thư mục trên Google Drive bằng mật khẩu/Salt (`rclone config create`). **Mật khẩu và Salt tuyệt đối không ghi log và không lưu vào `rclone-easy.json`** (rclone tự lưu dạng obscured trong `rclone.conf`).
- **4 chế độ đồng bộ trực quan:** `copy` (tải lên an toàn), `sync` (đồng bộ gương), `bisync` (2 chiều), `restore` (tải & giải mã về lại máy).
- **100% Portable & UTF-8 sạch:** mọi cài đặt, bộ đồng bộ, mẫu đơn lẻ và lịch sử nằm gọn trong `rclone-easy.json` cạnh `rclone-easy.exe` (ghi nguyên tử `atomic write` + retry tránh xung đột Windows Defender, tự rút gọn `log_tail`).
- **Giao diện Fluent Sáng / Tối / Theo hệ thống:** không phụ thuộc CDN ngoài, chạy mượt ngay cả khi không có kết nối ngoài tới thư viện giao diện.
- **Tích hợp sẵn Tab Tác vụ đơn lẻ:** hỗ trợ `copy`, `sync`, `move`, `bisync`, `check`, `ls`, `size`, `about`, `delete` kèm nút đảo chiều Nguồn ↔ Đích và lưu mẫu.
- **Không thư viện ngoài (Zero dependencies):** viết hoàn toàn bằng Go 1.24 standard library, toàn bộ HTML/CSS/JS nhúng thẳng vào file `.exe` qua `go:embed`.

---

## Hướng dẫn sử dụng nhanh trên Windows 11

### 1. Cài đặt `rclone`
Nếu máy chưa có `rclone`, mở Windows Terminal và chạy:
```powershell
winget install Rclone.Rclone
```
*(Hoặc đặt trực tiếp file `rclone.exe` vào cùng thư mục với `rclone-easy.exe` — ứng dụng sẽ tự phát hiện.)*

### 2. Tải & chạy Rclone Easy `v0.1`
1. Tải **`rclone-easy.exe`** (và tùy chọn `SHA256SUMS.txt` để đối chiếu) tại trang [Releases v0.1](https://github.com/tuansun/rclone-easy/releases/tag/v0.1).
2. Chép `rclone-easy.exe` vào một thư mục riêng (ví dụ `D:\Tools\RcloneEasy\`).
3. Bấm đúp vào `rclone-easy.exe` — file **`rclone-easy.json`** sẽ tự động được tạo ngay cùng thư mục. Khi muốn sao lưu hoặc chuyển máy, chỉ cần chép cả thư mục này.

### 3. Tạo Remote mã hóa trên Google Drive *(chỉ cần làm 1 lần)*
1. Vào tab **Cài đặt & Remote** → bấm **Mở rclone config** để tạo remote Google Drive gốc (ví dụ `gdrive`, chọn loại `drive`, đăng nhập bằng trình duyệt).
2. Quay lại app → bấm **+ Tạo Remote mã hóa**:
   - Remote Google Drive gốc: `gdrive:`
   - Thư mục chứa dữ liệu mã hóa trên Drive: `VaultEncrypted`
   - Tên remote mã hóa mới: `gdrive-crypt`
   - Nhập mật khẩu mã hóa (và Salt tùy chọn).
3. **Quan trọng:** hãy sao lưu mật khẩu & Salt ở nơi an toàn (trình quản lý mật khẩu). Mất mật khẩu sẽ không thể giải mã dữ liệu trên Drive!

### 4. Đồng bộ nhiều thư mục Local vào 1 thư mục mã hóa
1. Ở tab **Đồng bộ nhiều thư mục**, chọn remote `gdrive-crypt:` (nhãn xanh **Đã mã hóa (crypt)**).
2. Điền thư mục gốc trên đích mã hóa (ví dụ `PC_Backup`).
3. Chọn chế độ (`copy` / `sync` / `bisync` / `restore`).
4. Bấm **+ Thêm thư mục từ máy tính** để thêm từng thư mục local — app tự ánh xạ mỗi thư mục sang một thư mục con riêng.
5. Bấm **Lưu bộ** → **Chạy thử toàn bộ (Dry-run)** để kiểm tra an toàn → **Đồng bộ ngay**.

---

## Lệnh CLI phụ *(dùng kèm Windows Task Scheduler)*

```powershell
# Xem danh sách bộ đồng bộ, mẫu đơn lẻ và lịch sử gần nhất
rclone-easy.exe list

# Chạy thử 1 bộ đồng bộ đã lưu
rclone-easy.exe sync-group "Sao lưu PC cá nhân" --dry-run

# Chạy thật (tự động ghi lịch sử vào rclone-easy.json)
rclone-easy.exe sync-group "Sao lưu PC cá nhân"

# Chạy 1 mẫu đơn lẻ
rclone-easy.exe run "Tên mẫu"
```

---

## Tự biên dịch từ mã nguồn

Trên Windows:
```bat
scripts\build.bat
```

Trên Linux / macOS (cross-compile sang Windows 11 x64):
```bash
go vet ./...
go test -v -race ./...
GOOS=windows GOARCH=amd64 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/rclone-easy.exe .
```

### Cấu trúc thư mục
```text
rclone-easy/
├── main.go                       # Entrypoint, single-instance lock, auto-exit watchdog & CLI replay
├── internal/
│   ├── model/types.go            # SyncGroup, FolderMapping, Preset, HistoryEntry, RunState
│   ├── store/store.go            # Lưu trữ atomic UTF-8 JSON (rclone-easy.json)
│   ├── rclone/
│   │   ├── command.go            # Xây dựng tham số an toàn (không ghép chuỗi shell)
│   │   ├── group.go              # Kiểm tra xung đột/lồng thư mục & tạo kế hoạch batch + _Archive
│   │   └── runner.go             # Dò tìm rclone, quản lý crypt remote, chạy & stream SSE
│   ├── platform/                 # Helper Windows 11 (Edge --app, STA Dialog, Explorer) & Unix
│   └── server/
│       ├── server.go             # REST API, SSE thời gian thực & bảo vệ CSRF loopback
│       └── web/                  # Giao diện Windows 11 Fluent nhúng bằng go:embed
├── scripts/build.bat             # Script biên dịch nhanh trên Windows
└── .github/workflows/ci.yml      # CI tự động vet, test -race và build .exe
```

---

## Trách nhiệm pháp lý & Giấy phép

- Dự án được phát hành theo **[Giấy phép MIT](LICENSE)** (`Copyright (c) 2026 tuansun`).
- **[tuansun](https://github.com/tuansun)** là chủ sở hữu dự án, người khởi xướng ý tưởng và **chịu trách nhiệm pháp lý** đối với việc phát hành, phân phối phần mềm này.
- **Khuyến nghị sử dụng an toàn:** phần mềm cung cấp sẵn dưới dạng *"AS IS"* theo giấy phép MIT. Luôn sao lưu riêng mật khẩu/Salt mã hóa của `rclone`, chạy **Dry-run** trước khi chạy thật trên dữ liệu quan trọng, và duy trì bản sao lưu dự phòng theo quy tắc 3-2-1.
- Vì `v0.1` là bản phát hành đầu tiên, các hộp thoại gốc Windows (`FolderBrowserDialog`, `OpenFileDialog`, `msedge.exe --app`, `explorer.exe /select`) mới được kiểm chứng biên dịch chéo bằng `GOOS=windows go vet` — rất mong nhận phản hồi/Issue nếu bạn gặp bất kỳ lỗi nhỏ nào trên Windows 11 thực tế!
