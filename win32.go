package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modGdi32    = windows.NewLazySystemDLL("gdi32.dll")
	modShell32  = windows.NewLazySystemDLL("shell32.dll")
	modDwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForWindow               = modUser32.NewProc("GetDpiForWindow")
	procGetWindowLongPtrW             = modUser32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW             = modUser32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW               = modUser32.NewProc("CallWindowProcW")
	procSetWindowPos                  = modUser32.NewProc("SetWindowPos")
	procShowWindow                    = modUser32.NewProc("ShowWindow")
	procIsWindowVisible               = modUser32.NewProc("IsWindowVisible")
	procIsIconic                      = modUser32.NewProc("IsIconic")
	procSetForegroundWindow           = modUser32.NewProc("SetForegroundWindow")
	procGetWindowRect                 = modUser32.NewProc("GetWindowRect")
	procSystemParametersInfoW         = modUser32.NewProc("SystemParametersInfoW")
	procReleaseCapture                = modUser32.NewProc("ReleaseCapture")
	procSendMessageW                  = modUser32.NewProc("SendMessageW")
	procPostMessageW                  = modUser32.NewProc("PostMessageW")
	procDestroyWindow                 = modUser32.NewProc("DestroyWindow")
	procFindWindowW                   = modUser32.NewProc("FindWindowW")
	procCreatePopupMenu               = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW                   = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu                = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu                   = modUser32.NewProc("DestroyMenu")
	procGetCursorPos                  = modUser32.NewProc("GetCursorPos")
	procGetDC                         = modUser32.NewProc("GetDC")
	procReleaseDC                     = modUser32.NewProc("ReleaseDC")
	procCreateIconIndirect            = modUser32.NewProc("CreateIconIndirect")
	procDestroyIcon                   = modUser32.NewProc("DestroyIcon")
	procSetWindowCompositionAttribute = modUser32.NewProc("SetWindowCompositionAttribute")

	procCreateDIBSection = modGdi32.NewProc("CreateDIBSection")
	procCreateBitmap     = modGdi32.NewProc("CreateBitmap")
	procDeleteObject     = modGdi32.NewProc("DeleteObject")

	procShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = modShell32.NewProc("ShellExecuteW")

	procDwmSetWindowAttribute = modDwmapi.NewProc("DwmSetWindowAttribute")
	procCreateMutexW          = modKernel32.NewProc("CreateMutexW")
)

const (
	wmClose         = 0x0010
	wmSetIcon       = 0x0080
	wmNCLButtonDown = 0x00A1
	wmCommand       = 0x0111
	wmExitSizeMove  = 0x0232
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B
	wmApp           = 0x8000
	wmTrayIcon      = wmApp + 100
	wmShowExisting  = wmApp + 101

	htCaption = 2

	swHide     = 0
	swShow     = 5
	swMinimize = 6
	swRestore  = 9

	wsPopup       = 0x80000000
	wsClipChild   = 0x02000000
	wsMinimizeBox = 0x00020000
	wsSysMenu     = 0x00080000
	wsExAppWindow = 0x00040000

	hwndTopmost   = ^uintptr(0)     // -1
	hwndNoTopmost = ^uintptr(0) - 1 // -2

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	spiGetWorkArea = 0x0030

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmReturnCmd   = 0x0100

	dwmwaWindowCornerPreference = 33
	dwmwaBorderColor            = 34
	dwmwcpRound                 = 2

	trayMenuShowHide  = 1001
	trayMenuMinimize  = 1002
	trayMenuRefresh   = 1003
	trayMenuTopmost   = 1004
	trayMenuCompact   = 1005
	trayMenuAutostart = 1006
	trayMenuQuit      = 1009

	startupRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupRegistryName = "AgyQuotaWidget"
	windowTitleText     = "AGY Quota Widget"
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winPoint struct {
	X, Y int32
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

func enablePerMonitorDPI() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (HANDLE)-4
	const ctxPerMonitorV2 = ^uintptr(3)
	_, _, _ = procSetProcessDpiAwarenessContext.Call(ctxPerMonitorV2)
}

func acquireSingleInstance() (uintptr, bool) {
	name, _ := windows.UTF16PtrFromString(`Local\AgyQuotaWidget_SingleInstance_v1`)
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return 0, true
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		// Bring existing widget window to foreground
		title, _ := windows.UTF16PtrFromString(windowTitleText)
		if existing, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(title))); existing != 0 {
			_, _, _ = procPostMessageW.Call(existing, wmShowExisting, 0, 0)
		}
		_ = windows.CloseHandle(windows.Handle(h))
		return 0, false
	}
	return h, true
}

func getWindowLongPtr(hwnd uintptr, index int32) uintptr {
	idx := uintptr(int64(index))
	v, _, _ := procGetWindowLongPtrW.Call(hwnd, idx)
	return v
}

func setWindowLongPtr(hwnd uintptr, index int32, val uintptr) uintptr {
	idx := uintptr(int64(index))
	v, _, _ := procSetWindowLongPtrW.Call(hwnd, idx, val)
	return v
}

func getDPIScale(hwnd uintptr) float64 {
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		return 1.0
	}
	return float64(dpi) / 96.0
}

func getWorkArea() winRect {
	var r winRect
	_, _, _ = procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&r)), 0)
	if r.Right <= r.Left || r.Bottom <= r.Top {
		return winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	}
	return r
}

func configureFramelessWidgetWindow(hwnd uintptr, hicon uintptr, logicalW, logicalH int, settings WidgetSettings) {
	// Frameless popup that still supports minimize-to-taskbar. The window is still
	// hidden here; ShowWindow below makes it visible, so WS_VISIBLE is not set by hand.
	const gwlStyle = -16
	const gwlExStyle = -20
	style := uintptr(wsPopup | wsClipChild | wsMinimizeBox | wsSysMenu)
	setWindowLongPtr(hwnd, gwlStyle, style)

	exStyle := getWindowLongPtr(hwnd, gwlExStyle)
	exStyle |= wsExAppWindow
	setWindowLongPtr(hwnd, gwlExStyle, exStyle)

	// Windows 11 rounded corners + subtle border
	cornerPref := uint32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&cornerPref)), unsafe.Sizeof(cornerPref))
	borderColor := uint32(0x006A3A0B) // BGR: match the #0B3A6A glass tint
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&borderColor)), unsafe.Sizeof(borderColor))

	if hicon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, 0, hicon) // ICON_SMALL
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, 1, hicon) // ICON_BIG
	}

	scale := getDPIScale(hwnd)
	physW := int(float64(logicalW) * scale)
	physH := int(float64(logicalH) * scale)

	wa := getWorkArea()
	x := int(wa.Right) - physW - int(20*scale)
	y := int(wa.Bottom) - physH - int(20*scale)

	if settings.HasWindowPos {
		x = settings.WindowX
		y = settings.WindowY
		// Clamp inside visible work area
		if x < int(wa.Left)-physW+80 {
			x = int(wa.Left) + 20
		}
		if x > int(wa.Right)-80 {
			x = int(wa.Right) - physW - 20
		}
		if y < int(wa.Top) {
			y = int(wa.Top) + 20
		}
		if y > int(wa.Bottom)-60 {
			y = int(wa.Bottom) - physH - 20
		}
		// A position saved for a narrower window must not leave this one cut off.
		if x+physW > int(wa.Right) {
			x = int(wa.Right) - physW - int(12*scale)
		}
		if y+physH > int(wa.Bottom) {
			y = int(wa.Bottom) - physH - int(12*scale)
		}
	}

	zOrder := hwndNoTopmost
	if settings.AlwaysOnTop {
		zOrder = hwndTopmost
	}

	_, _, _ = procSetWindowPos.Call(
		hwnd,
		zOrder,
		uintptr(x),
		uintptr(y),
		uintptr(physW),
		uintptr(physH),
		swpFrameChanged,
	)
	_, _, _ = procShowWindow.Call(hwnd, swShow)
}

func resizeWidgetWindow(hwnd uintptr, logicalW, logicalH int) {
	scale := getDPIScale(hwnd)
	physW := int(float64(logicalW) * scale)
	physH := int(float64(logicalH) * scale)

	var r winRect
	_, _, _ = procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	wa := getWorkArea()

	x := int(r.Left)
	y := int(r.Top)
	// Keep bottom edge inside work area when expanding
	if y+physH > int(wa.Bottom) {
		y = int(wa.Bottom) - physH - int(12*scale)
		if y < int(wa.Top) {
			y = int(wa.Top) + int(12*scale)
		}
	}
	if x+physW > int(wa.Right) {
		x = int(wa.Right) - physW - int(12*scale)
	}

	_, _, _ = procSetWindowPos.Call(
		hwnd,
		0,
		uintptr(x),
		uintptr(y),
		uintptr(physW),
		uintptr(physH),
		swpNoZOrder|swpNoActivate,
	)
}

func setWindowTopmost(hwnd uintptr, topmost bool) {
	const flags = swpNoMove | swpNoSize | swpNoActivate
	// Asking for topmost directly is sometimes ignored (the call succeeds but
	// WS_EX_TOPMOST never appears); dropping to non-topmost first makes it stick.
	_, _, _ = procSetWindowPos.Call(hwnd, hwndNoTopmost, 0, 0, 0, 0, flags)
	if topmost {
		_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, flags)
	}
}

type accentPolicy struct{ state, flags, gradientColor, animationID uint32 }

type windowCompositionAttribData struct {
	attrib uint32
	data   unsafe.Pointer
	size   uintptr
}

// enableGlassWindow asks Windows to blur whatever is behind the window, turning
// the (already see-through) window into a sheet of frosted glass. It reports
// false when the blur is unavailable; the page then draws its own backdrop.
func enableGlassWindow(hwnd uintptr) bool {
	if procSetWindowCompositionAttribute.Find() != nil {
		return false
	}
	const (
		wcaAccentPolicy        = 19
		accentEnableBlurBehind = 3
	)
	policy := accentPolicy{state: accentEnableBlurBehind}
	data := windowCompositionAttribData{attrib: wcaAccentPolicy, data: unsafe.Pointer(&policy), size: unsafe.Sizeof(policy)}
	ok, _, _ := procSetWindowCompositionAttribute.Call(hwnd, uintptr(unsafe.Pointer(&data)))
	return ok != 0
}

func startNativeDrag(hwnd uintptr) {
	_, _, _ = procReleaseCapture.Call()
	_, _, _ = procSendMessageW.Call(hwnd, wmNCLButtonDown, htCaption, 0)
}

func minimizeToTaskbar(hwnd uintptr) {
	_, _, _ = procShowWindow.Call(hwnd, swMinimize)
}

func hideToTray(hwnd uintptr) {
	_, _, _ = procShowWindow.Call(hwnd, swHide)
}

func showAndFocusWindow(hwnd uintptr) {
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	}
	// Nudge Z-order briefly so Windows brings it cleanly above other windows
	_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize)
	if globalApp != nil && !globalApp.store.GetSettings().AlwaysOnTop {
		_, _, _ = procSetWindowPos.Call(hwnd, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

func toggleWindowVisibility(hwnd uintptr) {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	iconic, _, _ := procIsIconic.Call(hwnd)
	if vis == 0 || iconic != 0 {
		showAndFocusWindow(hwnd)
	} else {
		hideToTray(hwnd)
	}
}

func addTrayIcon(hwnd, hicon uintptr, tip string) {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = wmTrayIcon
	nid.HIcon = hicon
	copyUTF16(nid.SzTip[:], tip)
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func updateTrayTooltip(hwnd uintptr, tip string) {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifTip
	copyUTF16(nid.SzTip[:], tip)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func removeTrayIcon(hwnd uintptr) {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func showTrayContextMenu(hwnd uintptr, settings WidgetSettings) {
	hmenu, _, _ := procCreatePopupMenu.Call()
	if hmenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hmenu)

	vis, _, _ := procIsWindowVisible.Call(hwnd)
	iconic, _, _ := procIsIconic.Call(hwnd)
	toggleLabel := "Hiện Widget"
	if vis != 0 && iconic == 0 {
		toggleLabel = "Ẩn xuống khay hệ thống"
	}

	appendMenuItem(hmenu, mfString, trayMenuShowHide, toggleLabel)
	appendMenuItem(hmenu, mfString, trayMenuMinimize, "Thu gọn xuống Taskbar")
	appendMenuItem(hmenu, mfString, trayMenuRefresh, "Làm mới Quota ngay")
	appendMenuItem(hmenu, mfSeparator, 0, "")

	topFlags := uintptr(mfString)
	if settings.AlwaysOnTop {
		topFlags |= mfChecked
	}
	appendMenuItem(hmenu, topFlags, trayMenuTopmost, "Ghim trên cùng (Always on Top)")

	compactFlags := uintptr(mfString)
	if settings.CompactMode {
		compactFlags |= mfChecked
	}
	appendMenuItem(hmenu, compactFlags, trayMenuCompact, "Chế độ thu gọn (Compact)")

	autoFlags := uintptr(mfString)
	if isLaunchAtStartupEnabled() {
		autoFlags |= mfChecked
	}
	appendMenuItem(hmenu, autoFlags, trayMenuAutostart, "Khởi động cùng Windows")

	appendMenuItem(hmenu, mfSeparator, 0, "")
	appendMenuItem(hmenu, mfString, trayMenuQuit, "Tắt ứng dụng (Thoát)")

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)

	cmd, _, _ := procTrackPopupMenu.Call(
		hmenu,
		tpmRightButton|tpmBottomAlign|tpmReturnCmd,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		hwnd,
		0,
	)
	if cmd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmCommand, cmd, 0)
	}
}

func appendMenuItem(hmenu, flags, id uintptr, text string) {
	if text == "" {
		_, _, _ = procAppendMenuW.Call(hmenu, flags, id, 0)
		return
	}
	p, _ := windows.UTF16PtrFromString(text)
	_, _, _ = procAppendMenuW.Call(hmenu, flags, id, uintptr(unsafe.Pointer(p)))
}

func copyUTF16(dst []uint16, s string) {
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	maxLen := len(dst) - 1
	if len(u16) > maxLen {
		u16 = u16[:maxLen]
	}
	copy(dst, u16)
	dst[len(dst)-1] = 0
}

func isLaunchAtStartupEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, startupRegistryPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(startupRegistryName)
	return err == nil && strings.TrimSpace(val) != ""
}

func setLaunchAtStartup(enable bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, startupRegistryPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	if !enable {
		err := k.DeleteValue(startupRegistryName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}

	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(startupRegistryName, fmt.Sprintf(`"%s"`, exePath))
}

func openExternalURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(trimmed, "https://") && !strings.HasPrefix(trimmed, "http://") {
		return fmt.Errorf("URL không hợp lệ")
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(trimmed)
	r, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0,
		0,
		swShow,
	)
	if r <= 32 {
		return fmt.Errorf("không thể mở trình duyệt (code %d)", r)
	}
	return nil
}
