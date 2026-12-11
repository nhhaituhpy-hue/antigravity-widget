# AGY Quota Widget (Windows · Go)

Desktop widget siêu nhẹ viết bằng **Go** (`~3.6 MB`, không cần cài thêm runtime) dùng **Antigravity CLI (`agy`) chính thức** để theo dõi quota model, AI credits và chuyển nhanh giữa nhiều tài khoản Google Antigravity.

## Tính năng chính

1. **Lưu trữ & Quản lý nhiều tài khoản Antigravity (`agy`)**
   - Tự động nhận diện tài khoản đang đăng nhập (`agy login --status`).
   - Nút **`+ Login`** để đăng nhập thêm tài khoản Google Antigravity qua luồng Google OAuth chính chủ (`agy logout` → `agy login`), tự động lưu profile và snapshot quota mới nhất.
   - Đổi tên gợi nhớ cho từng tài khoản (ví dụ: *Cá nhân*, *Công việc*, *Pro #2*) và xóa khỏi danh sách khi không cần.

2. **Thanh hiển thị Quota Model & AI Credits**
   - Đọc trực tiếp từ `agy usage --json` (giới hạn **5 giờ** và **theo tuần** cho từng nhóm model như Gemini Models, Claude & GPT models).
   - Hiển thị đồng hồ đếm ngược thời gian reset trực tiếp (tự báo khi đã đến giờ reset).
   - Đọc số dư **AI Credits** từ `agy -p "/credits" --output-format json` và nút mở trang quản lý/nâng cấp.

3. **Fast-Switch giữa các tài khoản**
   - Thanh tab tài khoản + nút mũi tên `‹` / `›` (hoặc phím tắt `Alt + ←` / `Alt + →`) để chuyển xem nhanh quota của từng tài khoản ngay lập tức.
   - Tab **Tất cả** để so sánh quota của mọi tài khoản cùng lúc.
   - Nút **Đổi phiên (OAuth) ⇄** khi xem tài khoản đã lưu để chuyển `agy` sang tài khoản đó qua Google OAuth chính chủ và đồng bộ quota trực tiếp.

4. **Trải nghiệm Desktop Widget trên Windows**
   - Kéo thả tự do trên màn hình desktop, tự nhớ vị trí cửa sổ.
   - **Thu gọn xuống Taskbar** (`—`), **Ẩn xuống khay hệ thống / System Tray** (`⌄`), click icon dưới khay hệ thống để ẩn/hiện nhanh.
   - Chế độ **Compact Mode** siêu gọn.
   - Tùy chọn **Ghim trên cùng (Always on Top)**, **Khởi động cùng Windows**, **Tự động làm mới**, và **Tắt hẳn ứng dụng** (cả trong giao diện Cài đặt lẫn menu chuột phải ở System Tray).

## Cách chạy

Mở trực tiếp file:
```powershell
.\AgyWidget.exe
```

## Tự biên dịch lại từ mã nguồn

```powershell
go build -ldflags="-H=windowsgui -s -w" -o AgyWidget.exe .
```

## Dữ liệu lưu trữ

File cấu hình và lịch sử snapshot quota được lưu tại:
`%APPDATA%\AgyWidget\state.json`
