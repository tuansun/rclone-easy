# Changelog

## v0.2 (2026-12-28)

Bản cập nhật lớn dựa trên phản hồi thực tế khi chạy `v0.1` trên Windows 11 (`rclone v1.76.1`, Edge `--app`).

### Sửa lỗi & Cải thiện độ ổn định
- **Không cần tắt mở lại app sau khi kết nối Google Drive / cài rclone:**
  - Bổ sung quét thư mục `WinGet\Packages\Rclone.Rclone*` trong `DiscoverRclone`.
  - Tự động làm mới danh sách remote & trạng thái `rclone` khi quay lại cửa sổ ứng dụng (`window.focus`) và thêm nút `↻` ngay cạnh dropdown remote trong modal tạo kho mã hóa.
  - Thêm nút **Kết nối Google Drive (1-click)** gọi `rclone config create <name> drive` để mở thẳng OAuth Google trên trình duyệt (bỏ qua 12 câu hỏi CLI) và tự cập nhật danh sách remote ngay khi xong.
  - Hỗ trợ nhập **Client ID & Client Secret riêng** cho Google Drive theo khuyến nghị chính thức của rclone ([making-your-own-client-id](https://rclone.org/drive/#making-your-own-client-id)) để tránh nghẽn/sập ID dùng chung — không lưu secret vào `rclone-easy.json` và tự che thành `***` trong thông báo lỗi.
- **Sửa lỗi "Duyệt Cloud":**
  - Nâng timeout lên 35s, dùng `rclone lsf --dirs-only --format p --max-depth 1`, tách riêng `stdout`/`stderr`, tự dự phòng `rclone lsd` khi cần.
  - Kho mã hóa trống hoặc thư mục gốc chưa tạo trên Google Drive không còn báo lỗi đỏ — app tự quay về thư mục gốc kèm thông báo nhẹ nhàng.
  - Khi tạo remote `crypt` mới, tự động `mkdir` thư mục gốc mã hóa (best-effort) và bổ sung ô **`+ Tạo thư mục`** ngay trong hộp thoại **Duyệt Cloud**.
- **Chống treo Edge ("Wait or Close") khi đồng bộ nhiều file:**
  - Backend gom nhóm dòng log (`job_logs`) mỗi **120ms** hoặc **25 dòng**, tiết lưu tiến độ (`job_progress`) tối đa **4 lần/giây**, giới hạn bộ nhớ live log còn **300 dòng**.
  - Frontend tách riêng cập nhật thanh tiến độ (chỉ chạm 2 DOM node), dùng `setTimeout(150ms)` + `requestAnimationFrame` để flush log, giữ tối đa **250 dòng** trong DOM và cho phép bật/tắt **Ẩn/Hiện log**.
- **Tự lưu bộ đồng bộ khi bấm Chạy:** khắc phục tình trạng bộ đã lưu hiển thị `(0)` lệch với danh sách thư mục đang mở trên màn hình.

### Tinh gọn giao diện ("Easy" hơn)
- Bỏ nút trùng lặp **`Duyệt`** cạnh **`Chọn`** trên các ô thư mục máy tính và bỏ nút `+ Thêm dòng trống` thừa (chỉ giữ **`+ Thêm thư mục`** và **`Chọn`**).
- Chuyển 4 thẻ chế độ lớn thành thanh pill 4 nút gọn nhẹ kèm 1 dòng mô tả.
- Thu gọn mặc định phần **Tùy chọn an toàn & Nâng cao** (vẫn hiện các chip bảo vệ đang bật) và **Xem lệnh rclone** để màn hình chính thoáng và dễ nhìn hơn.
- Đưa bộ lọc **Lịch sử** (ô tìm kiếm + dropdown trạng thái) về 1 hàng ngang gọn gàng, ẩn khối lệnh CLI dài khỏi thẻ lịch sử (giữ đầy đủ trong hộp thoại **Xem log**).
- Sắp xếp lại thứ tự menu bên trái: **Đồng bộ** → **Lịch sử** → **Lệnh đơn** → **Cài đặt & Remote**.

## v0.1 (2026-12-27)

Phiên bản đầu tiên của **Rclone Easy** — ứng dụng portable đơn file cho Windows 11 giúp đồng bộ nhiều thư mục local vào cùng 1 thư mục mã hóa (`crypt`) trên Google Drive bằng `rclone`.

### Tính năng nổi bật
- **Giao diện Windows 11 Fluent nhúng sẵn (Sáng / Tối / Theo hệ thống):** chạy dưới dạng cửa sổ độc lập Microsoft Edge `--app` (có fallback Chrome/trình duyệt mặc định), không mở cửa sổ console đen (`-H=windowsgui`).
- **Đồng bộ nhiều thư mục → 1 thư mục mã hóa Google Drive:** tự phát hiện và ưu tiên remote `crypt`, cảnh báo bảo mật nếu chọn remote chưa mã hóa.
- **4 chế độ rõ ràng:** `copy` (tải lên an toàn), `sync` (đồng bộ gương), `bisync` (2 chiều), `restore` (tải & giải mã về lại máy).
- **Trợ lý tạo Remote mã hóa (`crypt`) tích hợp sẵn:** bọc 1 thư mục Google Drive bằng mật khẩu/Salt qua `rclone config create`; **không bao giờ lưu hay ghi log mật khẩu/Salt**.
- **5 lá chắn bảo vệ dữ liệu:**
  1. Tự gợi ý thư mục con riêng & chặn trùng tên / lồng cha-con / để trống subpath khi chạy nhiều thư mục.
  2. Chặn `sync` khi thư mục local đang rỗng hoặc ổ đĩa rời chưa cắm.
  3. Tự động đẩy file cũ/bị xóa sang `<remote>:<base>/_Archive/<timestamp>/<subpath>` qua `--backup-dir`.
  4. Xem trước toàn bộ lệnh & hỗ trợ **Chạy thử toàn bộ (Dry-run)** cùng hộp thoại xác nhận cho lệnh nguy hiểm.
  5. Nút **Dừng** giữa chừng & **Chạy lại riêng các thư mục bị lỗi** từ lịch sử.
- **Lưu trữ portable 1 file JSON:** toàn bộ cài đặt, bộ đồng bộ, mẫu đơn lẻ và lịch sử nằm trong `rclone-easy.json` ngay cạnh file `.exe` (ghi nguyên tử, UTF-8 tiếng Việt sạch, tự rút gọn `log_tail`).
- **Tác vụ đơn lẻ & Mẫu lệnh:** hỗ trợ `copy`, `sync`, `move`, `bisync`, `check`, `ls`, `size`, `about`, `delete` kèm nút đảo chiều Nguồn ↔ Đích.
- **CLI phụ (bonus):** 3 lệnh `list`, `sync-group`, `run` dùng chung `rclone-easy.json` để tích hợp Windows Task Scheduler.

### Đóng góp
- **Ý tưởng, định hướng & Chịu trách nhiệm pháp lý:** [tuansun](https://github.com/tuansun)
- **Lập trình & Phát triển (Coder / Dev):** Antigravity (Google DeepMind)
