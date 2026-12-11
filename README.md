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

3. **Fast-Switch giữa các tài khoản (không cần trình duyệt)**
   - Thanh tab tài khoản + nút mũi tên `‹` / `›` (hoặc phím tắt `Alt + ←` / `Alt + →`) để chuyển xem nhanh quota của từng tài khoản ngay lập tức.
   - Tab **Tất cả** để so sánh quota của mọi tài khoản cùng lúc.
   - Sau lần đăng nhập OAuth đầu tiên, credential của `agy` (Windows Credential Manager, target `gemini:antigravity`) được trích xuất, niêm phong bằng DPAPI và lưu kèm tài khoản. Nút **Chuyển ngay ⇄** chỉ cần ghi lại credential đó rồi đồng bộ quota — **không mở trình duyệt**. Tab có biểu tượng ⚿ là tài khoản đã lưu phiên; ở compact mode badge **CACHE ⇄** bấm được để chuyển tức thì.
   - Nếu credential bị thu hồi/hết hạn, widget tự khôi phục credential cũ và quay lại luồng OAuth một lần.

4. **Trải nghiệm Desktop Widget trên Windows**
   - Kéo thả tự do trên màn hình desktop, tự nhớ vị trí cửa sổ.
   - **Thu gọn xuống Taskbar** (`—`), **Ẩn xuống khay hệ thống / System Tray** (`⌄`), click icon dưới khay hệ thống để ẩn/hiện nhanh.
   - Chế độ **Compact Mode** siêu gọn.
   - Tùy chọn **Ghim trên cùng (Always on Top)**, **Khởi động cùng Windows**, **Tự động làm mới**, và **Tắt hẳn ứng dụng** (cả trong giao diện Cài đặt lẫn menu chuột phải ở System Tray).

## Cách chạy

Shortcut **AGY Quota Widget** trên Desktop trỏ tới bản đã cài:
`%LOCALAPPDATA%\AgyWidget\AgyWidget.exe`

## Build & deploy

Chạy một lệnh — script tự `go vet`, `go test`, build, tắt app đang chạy, copy bản mới vào
`%LOCALAPPDATA%\AgyWidget` (nơi shortcut trỏ tới) và khởi động lại:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\build.ps1
```

Tùy chọn: `-NoRestart` (chỉ build + deploy), `-SkipTests` (bỏ qua vet/test).

Build tay (không deploy) nếu cần:

```powershell
go build -ldflags="-H=windowsgui -s -w" -o AgyWidget.exe .
```

## Dữ liệu lưu trữ

File cấu hình, credential và lịch sử snapshot quota được lưu tại:
`%APPDATA%\AgyWidget\state.json`

Credential của từng tài khoản được niêm phong bằng DPAPI (gắn với user + máy hiện tại) trước khi ghi xuống file, nên copy `state.json` sang máy khác là vô dụng.
