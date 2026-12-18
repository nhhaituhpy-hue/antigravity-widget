package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed ui/index.html
var embeddedHTML string

const (
	widgetWidthNormal   = 360
	widgetHeightNormal  = 500
	widgetWidthCompact  = 340
	widgetHeightCompact = 128
)

type App struct {
	store *Store
	agy   *AgyClient
	wv    *webHost
	hwnd  uintptr
	hicon uintptr

	origWndProc uintptr
	quitting    bool
	glass       bool // Windows frosts what is behind the window

	mu          sync.Mutex
	isSyncing   bool
	isAuthFlow  bool
	authMessage string
	lastError   string
	authCancel  context.CancelFunc

	refreshResetCh chan struct{}
	stopCh         chan struct{}
}

var globalApp *App

func main() {
	runtime.LockOSThread()
	enablePerMonitorDPI()

	mutexHandle, ok := acquireSingleInstance()
	if !ok {
		return
	}
	defer func() {
		if mutexHandle != 0 {
			_ = windows.CloseHandle(windows.Handle(mutexHandle))
		}
	}()

	store := NewStore()
	// Sync registry startup state with persisted setting
	actualStartup := isLaunchAtStartupEnabled()
	store.UpdateSettings(func(s *WidgetSettings) {
		s.LaunchAtStartup = actualStartup
	})

	agy := NewAgyClient()

	settings := store.GetSettings()
	initW, initH := widgetWidthNormal, widgetHeightNormal
	if settings.CompactMode {
		initW, initH = widgetWidthCompact, widgetHeightCompact
	}

	wv := newWebHost(windowTitleText)
	if wv == nil {
		return
	}
	hwnd := wv.hwnd
	hicon := createAppIcon()
	defer func() {
		if hicon != 0 {
			_, _, _ = procDestroyIcon.Call(hicon)
		}
	}()

	app := &App{
		store:          store,
		agy:            agy,
		wv:             wv,
		hwnd:           hwnd,
		hicon:          hicon,
		refreshResetCh: make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
	}
	globalApp = app

	configureFramelessWidgetWindow(hwnd, hicon, initW, initH, settings)
	addTrayIcon(hwnd, hicon, "AGY Quota Widget")
	defer removeTrayIcon(hwnd)

	// Subclass window procedure to intercept Tray events, Close-to-Tray, and Position Save
	const gwlpWndProc = -4
	cb := windows.NewCallback(appWndProc)
	app.origWndProc = setWindowLongPtr(hwnd, gwlpWndProc, cb)

	// The window is sized and on screen by now, which the WebView2 control needs.
	if !wv.Embed(filepath.Join(appDataDir(), "webview2")) {
		return
	}
	setWindowTopmost(hwnd, settings.AlwaysOnTop)
	app.glass = enableGlassWindow(hwnd)

	app.bindFunctions()
	// Tell the page which material it is drawn on before its own script runs.
	wv.Init(fmt.Sprintf("window.__glassWindow=%t;", app.glass))
	wv.SetHtml(embeddedHTML)

	// Initial sync + periodic auto-refresh loop
	go app.SyncNow()
	go app.autoRefreshLoop()

	wv.Run()
	close(app.stopCh)
}

func appWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	app := globalApp
	if app != nil && hwnd == app.hwnd {
		switch msg {
		case wmClose:
			if !app.quitting && app.store.GetSettings().CloseToTray {
				hideToTray(hwnd)
				return 0
			}
			app.quitting = true
			removeTrayIcon(hwnd)
		case wmShowExisting:
			showAndFocusWindow(hwnd)
			return 0
		case wmExitSizeMove:
			var r winRect
			_, _, _ = procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
			app.store.UpdateSettings(func(s *WidgetSettings) {
				s.WindowX = int(r.Left)
				s.WindowY = int(r.Top)
				s.HasWindowPos = true
			})
		case wmTrayIcon:
			switch lp {
			case wmLButtonUp, wmLButtonDblClk:
				toggleWindowVisibility(hwnd)
				return 0
			case wmRButtonUp, wmContextMenu:
				showTrayContextMenu(hwnd, app.store.GetSettings())
				return 0
			}
			return 0
		case wmCommand:
			cmdID := wp & 0xFFFF
			switch cmdID {
			case trayMenuShowHide:
				toggleWindowVisibility(hwnd)
				return 0
			case trayMenuMinimize:
				minimizeToTaskbar(hwnd)
				return 0
			case trayMenuRefresh:
				go app.SyncNow()
				return 0
			case trayMenuTopmost:
				app.toggleAlwaysOnTop()
				return 0
			case trayMenuCompact:
				app.toggleCompactMode()
				return 0
			case trayMenuAutostart:
				app.toggleLaunchAtStartup()
				return 0
			case trayMenuQuit:
				app.quitNow()
				return 0
			}
		}
	}

	if app != nil && app.origWndProc != 0 {
		ret, _, _ := procCallWindowProcW.Call(app.origWndProc, hwnd, msg, wp, lp)
		return ret
	}
	return 0
}

func (a *App) bindFunctions() {
	_ = a.wv.Bind("getSnapshot", func() AppSnapshot {
		return a.snapshot()
	})
	_ = a.wv.Bind("syncNow", func() {
		go a.SyncNow()
	})
	_ = a.wv.Bind("selectAccount", func(email string) AppSnapshot {
		a.store.SelectAccount(email)
		return a.snapshot()
	})
	_ = a.wv.Bind("cycleAccount", func(delta int) AppSnapshot {
		a.store.CycleAccount(delta)
		return a.snapshot()
	})
	_ = a.wv.Bind("renameAccount", func(email, label string) AppSnapshot {
		a.store.RenameAccount(email, label)
		return a.snapshot()
	})
	_ = a.wv.Bind("removeAccount", func(email string) AppSnapshot {
		a.store.RemoveAccount(email)
		return a.snapshot()
	})
	_ = a.wv.Bind("loginNewAccount", func() {
		go a.runOAuthFlow("", "Đang mở trình duyệt đăng nhập tài khoản Google Antigravity mới...")
	})
	_ = a.wv.Bind("switchAccountOAuth", func(targetEmail string) {
		msg := "Đang mở trình duyệt để đăng nhập tài khoản khác..."
		if targetEmail != "" {
			if a.store.HasCredential(targetEmail) {
				msg = fmt.Sprintf("Đang chuyển sang %s — dùng phiên đã lưu, không mở trình duyệt...", targetEmail)
			} else {
				msg = fmt.Sprintf("Đang chuyển sang %s — hãy chọn tài khoản này trên trình duyệt...", targetEmail)
			}
		}
		go a.runOAuthFlow(targetEmail, msg)
	})
	_ = a.wv.Bind("logoutActive", func() {
		go a.runLogout()
	})
	_ = a.wv.Bind("cancelAuth", func() {
		a.mu.Lock()
		if a.authCancel != nil {
			a.authCancel()
		}
		a.mu.Unlock()
	})
	_ = a.wv.Bind("startDrag", func() {
		startNativeDrag(a.hwnd)
	})
	_ = a.wv.Bind("minimizeWindow", func() {
		minimizeToTaskbar(a.hwnd)
	})
	_ = a.wv.Bind("hideToTray", func() {
		hideToTray(a.hwnd)
	})
	_ = a.wv.Bind("quitApp", func() {
		a.quitNow()
	})
	_ = a.wv.Bind("openURL", func(u string) error {
		return openExternalURL(u)
	})
	_ = a.wv.Bind("setAlwaysOnTop", func(on bool) AppSnapshot {
		a.store.UpdateSettings(func(s *WidgetSettings) {
			s.AlwaysOnTop = on
		})
		setWindowTopmost(a.hwnd, on)
		return a.snapshot()
	})
	_ = a.wv.Bind("setCompactMode", func(compact bool) AppSnapshot {
		a.store.UpdateSettings(func(s *WidgetSettings) {
			s.CompactMode = compact
		})
		if compact {
			resizeWidgetWindow(a.hwnd, widgetWidthCompact, widgetHeightCompact)
		} else {
			resizeWidgetWindow(a.hwnd, widgetWidthNormal, widgetHeightNormal)
		}
		return a.snapshot()
	})
	_ = a.wv.Bind("setCloseToTray", func(enabled bool) AppSnapshot {
		a.store.UpdateSettings(func(s *WidgetSettings) {
			s.CloseToTray = enabled
		})
		return a.snapshot()
	})
	_ = a.wv.Bind("setAutoRefresh", func(minutes int) AppSnapshot {
		if minutes < 0 {
			minutes = 0
		}
		a.store.UpdateSettings(func(s *WidgetSettings) {
			s.AutoRefreshMinutes = minutes
		})
		select {
		case a.refreshResetCh <- struct{}{}:
		default:
		}
		return a.snapshot()
	})
	_ = a.wv.Bind("setLaunchAtStartup", func(enable bool) (AppSnapshot, error) {
		err := setLaunchAtStartup(enable)
		actual := isLaunchAtStartupEnabled()
		a.store.UpdateSettings(func(s *WidgetSettings) {
			s.LaunchAtStartup = actual
		})
		return a.snapshot(), err
	})
	_ = a.wv.Bind("resizeHeight", func(logicalHeight int) {
		if logicalHeight < 120 {
			logicalHeight = 120
		}
		if logicalHeight > 760 {
			logicalHeight = 760
		}
		w := widgetWidthNormal
		if a.store.GetSettings().CompactMode {
			w = widgetWidthCompact
		}
		resizeWidgetWindow(a.hwnd, w, logicalHeight)
	})
}

func (a *App) snapshot() AppSnapshot {
	a.mu.Lock()
	syncing := a.isSyncing
	authFlow := a.isAuthFlow
	authMsg := a.authMessage
	lastErr := a.lastError
	a.mu.Unlock()

	state := a.store.GetState()
	// Never hand the sealed refresh token to the webview; expose a boolean flag.
	for i := range state.Accounts {
		state.Accounts[i].HasCredential = state.Accounts[i].Credential != ""
		state.Accounts[i].Credential = ""
	}

	return AppSnapshot{
		PersistedState: state,
		AgyInstalled:   a.agy.Installed(),
		AgyPath:        a.agy.BinPath(),
		AgyVersion:     a.agy.Version(),
		IsSyncing:      syncing,
		IsAuthFlow:     authFlow,
		AuthMessage:    authMsg,
		LastError:      lastErr,
	}
}

func (a *App) pushStateToUI() {
	snap := a.snapshot()
	raw, err := json.Marshal(snap)
	if err != nil {
		return
	}
	tooltip := buildTrayTooltip(snap)
	a.wv.Dispatch(func() {
		updateTrayTooltip(a.hwnd, tooltip)
		a.wv.Eval("window.__onAppState && window.__onAppState(" + string(raw) + ");")
	})
}

func buildTrayTooltip(snap AppSnapshot) string {
	if snap.ActiveEmail == "" {
		return "AGY Quota Widget — Chưa đăng nhập"
	}
	var parts []string
	parts = append(parts, "AGY: "+snap.ActiveEmail)
	for _, acc := range snap.Accounts {
		if strings.EqualFold(acc.Email, snap.ActiveEmail) {
			for _, g := range acc.Groups {
				if len(g.Buckets) > 0 {
					// Pick 5h bucket if present, else first
					b := g.Buckets[0]
					for _, cand := range g.Buckets {
						if cand.Window == "5h" {
							b = cand
							break
						}
					}
					shortName := g.Name
					if strings.Contains(shortName, "Gemini") {
						shortName = "Gemini"
					} else if strings.Contains(shortName, "Claude") {
						shortName = "Claude/GPT"
					}
					pct := int(b.RemainingFraction*100 + 0.5)
					parts = append(parts, fmt.Sprintf("%s %d%%", shortName, pct))
				}
			}
			break
		}
	}
	tip := strings.Join(parts, " | ")
	if len(tip) > 120 {
		tip = tip[:120]
	}
	return tip
}

func (a *App) SyncNow() {
	a.mu.Lock()
	if a.isSyncing || a.isAuthFlow {
		a.mu.Unlock()
		return
	}
	a.isSyncing = true
	a.lastError = ""
	a.mu.Unlock()
	a.pushStateToUI()

	defer func() {
		a.mu.Lock()
		a.isSyncing = false
		a.mu.Unlock()
		a.pushStateToUI()
	}()

	if !a.agy.Installed() && !a.agy.Discover() {
		a.mu.Lock()
		a.lastError = "Không tìm thấy agy CLI. Hãy cài bằng lệnh: irm https://antigravity.google/cli/install.ps1 | iex"
		a.mu.Unlock()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	auth, err := a.agy.GetAuthStatus(ctx)
	if err != nil {
		a.mu.Lock()
		a.lastError = fmt.Sprintf("Lỗi kiểm tra trạng thái đăng nhập: %v", err)
		a.mu.Unlock()
		return
	}

	if !auth.SignedIn {
		a.store.SetActiveEmail("")
		return
	}

	// Fetch usage & credits concurrently
	var (
		wg         sync.WaitGroup
		groups     []QuotaGroup
		usageErr   error
		credits    CreditsInfo
		creditsErr error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		groups, usageErr = a.agy.GetUsage(ctx)
	}()
	go func() {
		defer wg.Done()
		credits, creditsErr = a.agy.GetCredits(ctx)
	}()
	wg.Wait()

	syncErr := ""
	if usageErr != nil {
		syncErr = usageErr.Error()
		a.mu.Lock()
		a.lastError = syncErr
		a.mu.Unlock()
	} else if creditsErr != nil {
		// Credits are optional on some plans; don't block quota display
		credits.Available = false
	}

	a.store.UpsertActiveSync(auth.Email, auth.Method, groups, credits, syncErr)

	// Refresh the saved keyring token: agy rewrites it whenever it refreshes
	// the access token, so keep our copy in sync with the live session.
	a.captureActiveCredential(auth.Email)
}

// waitForSyncIdle blocks until no sync is running (or ctx expires).
func (a *App) waitForSyncIdle(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		a.mu.Lock()
		busy := a.isSyncing
		a.mu.Unlock()
		if !busy {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// captureActiveCredential saves agy's current keyring token for email, so the
// account can be re-activated later without a browser login.
func (a *App) captureActiveCredential(email string) {
	if email == "" {
		return
	}
	blob, err := readAgyCredential()
	if err != nil || len(blob) == 0 {
		return
	}
	if got := credentialEmail(blob); got != "" && !strings.EqualFold(got, email) {
		return
	}
	// Skip the write when the live blob is unchanged (agy only rewrites it on
	// token refresh), so state.json is not rewritten on every sync.
	if existing := a.store.CredentialFor(email); len(existing) > 0 {
		if prev, err := unprotectSecret(existing); err == nil && bytes.Equal(prev, blob) {
			return
		}
	}
	sealed, err := protectSecret(blob)
	if err != nil {
		return
	}
	a.store.SaveCredential(email, sealed)
}

// switchToStoredCredential restores the saved keyring blob for email and checks
// that agy now reports that account. Returns false when there is no usable
// credential (never logged in with this build, or the refresh token was revoked).
func (a *App) switchToStoredCredential(ctx context.Context, email string) bool {
	sealed := a.store.CredentialFor(email)
	if len(sealed) == 0 {
		return false
	}
	blob, err := unprotectSecret(sealed)
	if err != nil || len(blob) == 0 {
		return false
	}
	blob = ensureUnifiedFlag(blob)
	if got := credentialEmail(blob); got != "" && !strings.EqualFold(got, email) {
		return false
	}

	backup, _ := readAgyCredential()
	if err := writeAgyCredential(blob); err != nil {
		return false
	}

	status, err := a.agy.GetAuthStatus(ctx)
	if err == nil && status.SignedIn && strings.EqualFold(status.Email, email) {
		return true
	}

	// The saved credential was rejected (expired/revoked). Put the previous one
	// back so the widget does not leave agy signed out unexpectedly.
	if len(backup) > 0 {
		_ = writeAgyCredential(backup)
	} else {
		_ = deleteAgyCredential()
	}
	return false
}

func (a *App) runOAuthFlow(targetEmail, message string) {
	a.mu.Lock()
	if a.isAuthFlow {
		a.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	a.isAuthFlow = true
	a.authMessage = message
	a.lastError = ""
	a.authCancel = cancel
	a.mu.Unlock()
	a.pushStateToUI()

	defer func() {
		cancel()
		a.mu.Lock()
		a.isAuthFlow = false
		a.authMessage = ""
		a.authCancel = nil
		a.mu.Unlock()
		a.pushStateToUI()
	}()

	if !a.agy.Installed() && !a.agy.Discover() {
		a.mu.Lock()
		a.lastError = "Không tìm thấy agy CLI trên máy."
		a.mu.Unlock()
		return
	}

	// A sync in flight would race with the credential swap (it could write the
	// previous account back). isAuthFlow is already set, so no new sync starts.
	a.waitForSyncIdle(ctx)

	// Fast path: reuse the OAuth credential captured on the first login so
	// switching between saved accounts never opens a browser.
	if targetEmail != "" {
		a.mu.Lock()
		a.authMessage = fmt.Sprintf("Đang chuyển phiên sang %s (không cần trình duyệt)...", targetEmail)
		a.mu.Unlock()
		a.pushStateToUI()

		if a.switchToStoredCredential(ctx, targetEmail) {
			a.store.SelectAccount(targetEmail)
			a.captureActiveCredential(targetEmail)
			a.mu.Lock()
			a.isAuthFlow = false
			a.authMessage = ""
			a.authCancel = nil
			a.mu.Unlock()
			a.SyncNow()
			return
		}
		if ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		a.authMessage = fmt.Sprintf("Phiên đã lưu của %s không dùng được — mở trình duyệt để đăng nhập lại...", targetEmail)
		a.mu.Unlock()
		a.pushStateToUI()
	}

	// Check current active account; if already signed in as someone else (or adding new), log out first.
	status, _ := a.agy.GetAuthStatus(ctx)
	if status.SignedIn {
		if targetEmail != "" && strings.EqualFold(status.Email, targetEmail) {
			// Already signed in as the requested account — just sync!
			a.mu.Lock()
			a.isAuthFlow = false
			a.authMessage = ""
			a.mu.Unlock()
			a.SyncNow()
			return
		}
		if err := a.agy.Logout(ctx); err != nil && ctx.Err() == nil {
			a.mu.Lock()
			a.lastError = fmt.Sprintf("Không thể đăng xuất phiên cũ: %v", err)
			a.mu.Unlock()
			return
		}
	}

	if err := a.agy.Login(ctx); err != nil {
		a.mu.Lock()
		if ctx.Err() == context.Canceled {
			a.lastError = "Đã hủy quá trình đăng nhập."
		} else if ctx.Err() == context.DeadlineExceeded {
			a.lastError = "Hết thời gian chờ đăng nhập trình duyệt (3 phút)."
		} else {
			a.lastError = fmt.Sprintf("Đăng nhập thất bại: %v", err)
		}
		a.mu.Unlock()
		return
	}

	// Select newly logged-in account & sync immediately
	newStatus, err := a.agy.GetAuthStatus(ctx)
	if err == nil && newStatus.SignedIn {
		a.store.UpsertActiveSync(newStatus.Email, newStatus.Method, nil, CreditsInfo{}, "")
		a.store.SelectAccount(newStatus.Email)
		a.captureActiveCredential(newStatus.Email)
	}

	a.mu.Lock()
	a.isAuthFlow = false
	a.authMessage = ""
	a.mu.Unlock()

	a.SyncNow()
}

func (a *App) runLogout() {
	a.mu.Lock()
	if a.isAuthFlow || a.isSyncing {
		a.mu.Unlock()
		return
	}
	a.isSyncing = true
	a.lastError = ""
	a.mu.Unlock()
	a.pushStateToUI()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err := a.agy.Logout(ctx)
	cancel()

	a.mu.Lock()
	a.isSyncing = false
	if err != nil {
		a.lastError = fmt.Sprintf("Lỗi đăng xuất: %v", err)
	}
	a.mu.Unlock()

	if err == nil {
		a.store.SetActiveEmail("")
	}
	a.pushStateToUI()
}

func (a *App) autoRefreshLoop() {
	for {
		mins := a.store.GetSettings().AutoRefreshMinutes
		if mins <= 0 {
			select {
			case <-a.refreshResetCh:
				continue
			case <-a.stopCh:
				return
			}
		}

		timer := time.NewTimer(time.Duration(mins) * time.Minute)
		select {
		case <-timer.C:
			a.SyncNow()
		case <-a.refreshResetCh:
			timer.Stop()
		case <-a.stopCh:
			timer.Stop()
			return
		}
	}
}

func (a *App) toggleAlwaysOnTop() {
	s := a.store.UpdateSettings(func(cfg *WidgetSettings) {
		cfg.AlwaysOnTop = !cfg.AlwaysOnTop
	})
	setWindowTopmost(a.hwnd, s.AlwaysOnTop)
	a.pushStateToUI()
}

func (a *App) toggleCompactMode() {
	s := a.store.UpdateSettings(func(cfg *WidgetSettings) {
		cfg.CompactMode = !cfg.CompactMode
	})
	if s.CompactMode {
		resizeWidgetWindow(a.hwnd, widgetWidthCompact, widgetHeightCompact)
	} else {
		resizeWidgetWindow(a.hwnd, widgetWidthNormal, widgetHeightNormal)
	}
	a.pushStateToUI()
}

func (a *App) toggleLaunchAtStartup() {
	want := !isLaunchAtStartupEnabled()
	_ = setLaunchAtStartup(want)
	actual := isLaunchAtStartupEnabled()
	a.store.UpdateSettings(func(cfg *WidgetSettings) {
		cfg.LaunchAtStartup = actual
	})
	a.pushStateToUI()
}

func (a *App) quitNow() {
	a.quitting = true
	a.wv.Dispatch(func() {
		removeTrayIcon(a.hwnd)
		_, _, _ = procDestroyWindow.Call(a.hwnd)
	})
}
