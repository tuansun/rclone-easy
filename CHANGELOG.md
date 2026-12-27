# Changelog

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
