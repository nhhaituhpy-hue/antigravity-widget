package main

// The widget's own top-level window with a WebView2 control inside it.
//
// go-webview2's ready-made window draws through a GDI redirection surface, and
// that surface stays opaque wherever it has been painted, so only part of the
// window ever turns see-through. A glass window has to be created with
// WS_EX_NOREDIRECTIONBITMAP, which is why the window is ours and only the
// library's lower-level edge.Chromium is used.

import (
	"encoding/json"
	"errors"
	"log"
	"reflect"
	"strconv"
	"sync"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var (
	procRegisterClassExW   = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW    = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW     = modUser32.NewProc("DefWindowProcW")
	procGetMessageW        = modUser32.NewProc("GetMessageW")
	procTranslateMessage   = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW   = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage    = modUser32.NewProc("PostQuitMessage")
	procPostThreadMessageW = modUser32.NewProc("PostThreadMessageW")
	procLoadCursorW        = modUser32.NewProc("LoadCursorW")
)

const (
	wmDestroy  = 0x0002
	wmMove     = 0x0003
	wmSize     = 0x0005
	wmActivate = 0x0006
	wmMoving   = 0x0216

	wsExNoRedirectionBitmap = 0x00200000
	idcArrow                = 32512
)

type wndClassExW struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
	private uint32
}

type rpcMessage struct {
	ID     int               `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

type webHost struct {
	hwnd     uintptr
	thread   uint32
	chromium *edge.Chromium

	mu       sync.Mutex
	bindings map[string]interface{}
	queue    []func()
}

var theHost *webHost

// newWebHost creates the window, still hidden and empty. It must be called on the
// locked main thread, which later runs Run.
func newWebHost(title string) *webHost {
	h := &webHost{bindings: map[string]interface{}{}, thread: windows.GetCurrentThreadId()}

	var instance windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &instance)
	className, _ := windows.UTF16PtrFromString("AgyQuotaWidget")
	titlePtr, _ := windows.UTF16PtrFromString(title)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassExW{
		wndProc:   windows.NewCallback(hostWndProc),
		instance:  instance,
		cursor:    cursor,
		className: className,
	}
	wc.size = uint32(unsafe.Sizeof(wc))
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	h.hwnd, _, _ = procCreateWindowExW.Call(
		wsExNoRedirectionBitmap,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsPopup|wsClipChild,
		0, 0, 0, 0,
		0, 0, uintptr(instance), 0,
	)
	if h.hwnd == 0 {
		return nil
	}
	theHost = h
	return h
}

// Embed creates the WebView2 control. Call it once the window is sized and shown:
// a control created inside a hidden, empty window never presents its first frame.
func (h *webHost) Embed(dataPath string) bool {
	c := edge.NewChromium()
	c.MessageCallback = h.onMessage
	c.DataPath = dataPath
	if !c.Embed(h.hwnd) {
		return false
	}
	h.chromium = c
	c.Resize()

	// Transparent page pixels stay transparent instead of being painted white.
	if c2 := c.GetController().GetICoreWebView2Controller2(); c2 != nil {
		_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{})
	}
	if settings, err := c.GetSettings(); err == nil {
		_ = settings.PutAreDefaultContextMenusEnabled(false)
		_ = settings.PutAreDevToolsEnabled(false)
	}
	return true
}

func hostWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	if h := theHost; h != nil && h.chromium != nil && hwnd == h.hwnd {
		switch msg {
		case wmMove, wmMoving:
			_ = h.chromium.NotifyParentWindowPositionChanged()
		case wmSize:
			h.chromium.Resize()
		case wmActivate:
			if wp != 0 {
				h.chromium.Focus()
			}
		case wmDestroy:
			_, _, _ = procPostQuitMessage.Call(0)
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// Run pumps messages until the window is destroyed.
func (h *webHost) Run() {
	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		if m.hwnd == 0 && m.message == wmApp {
			h.mu.Lock()
			q := h.queue
			h.queue = nil
			h.mu.Unlock()
			for _, f := range q {
				f()
			}
			continue
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// Dispatch runs f on the window's thread.
func (h *webHost) Dispatch(f func()) {
	h.mu.Lock()
	h.queue = append(h.queue, f)
	h.mu.Unlock()
	_, _, _ = procPostThreadMessageW.Call(uintptr(h.thread), wmApp, 0, 0)
}

func (h *webHost) Init(js string)      { h.chromium.Init(js) }
func (h *webHost) Eval(js string)      { h.chromium.Eval(js) }
func (h *webHost) SetHtml(html string) { h.chromium.NavigateToString(html) }

// Bind exposes f to the page as window[name](...) returning a Promise.
func (h *webHost) Bind(name string, f interface{}) error {
	v := reflect.ValueOf(f)
	if v.Kind() != reflect.Func {
		return errors.New("only functions can be bound")
	}
	if v.Type().NumOut() > 2 {
		return errors.New("function may only return a value or a value+error")
	}
	h.mu.Lock()
	h.bindings[name] = f
	h.mu.Unlock()

	nameJSON, _ := json.Marshal(name)
	h.Init("(function() { var name = " + string(nameJSON) + ";" + `
		var RPC = window._rpc = (window._rpc || {nextSeq: 1});
		window[name] = function() {
		  var seq = RPC.nextSeq++;
		  var promise = new Promise(function(resolve, reject) {
			RPC[seq] = { resolve: resolve, reject: reject };
		  });
		  window.external.invoke(JSON.stringify({
			id: seq,
			method: name,
			params: Array.prototype.slice.call(arguments),
		  }));
		  return promise;
		}
	})()`)
	return nil
}

func (h *webHost) onMessage(msg string) {
	var d rpcMessage
	if err := json.Unmarshal([]byte(msg), &d); err != nil {
		log.Printf("invalid RPC message: %v", err)
		return
	}
	slot := "window._rpc[" + strconv.Itoa(d.ID) + "]"
	settle := func(how string, payload []byte) {
		h.Dispatch(func() { h.Eval(slot + "." + how + "(" + string(payload) + "); " + slot + " = undefined") })
	}
	res, err := h.call(d)
	if err == nil {
		var b []byte
		if b, err = json.Marshal(res); err == nil {
			settle("resolve", b)
			return
		}
	}
	b, _ := json.Marshal(err.Error())
	settle("reject", b)
}

func (h *webHost) call(d rpcMessage) (interface{}, error) {
	h.mu.Lock()
	f, ok := h.bindings[d.Method]
	h.mu.Unlock()
	if !ok {
		return nil, nil
	}
	v := reflect.ValueOf(f)
	if len(d.Params) != v.Type().NumIn() {
		return nil, errors.New("function arguments mismatch")
	}
	args := make([]reflect.Value, len(d.Params))
	for i := range d.Params {
		arg := reflect.New(v.Type().In(i))
		if err := json.Unmarshal(d.Params[i], arg.Interface()); err != nil {
			return nil, err
		}
		args[i] = arg.Elem()
	}

	res := v.Call(args)
	asError := func(r reflect.Value) error {
		if e, _ := r.Interface().(error); e != nil {
			return e
		}
		return nil
	}
	isError := func(r reflect.Value) bool {
		return r.Type().Implements(reflect.TypeOf((*error)(nil)).Elem())
	}
	switch len(res) {
	case 0:
		return nil, nil
	case 1:
		if isError(res[0]) {
			return nil, asError(res[0])
		}
		return res[0].Interface(), nil
	default:
		if !isError(res[1]) {
			return nil, errors.New("second return value must be an error")
		}
		if err := asError(res[1]); err != nil {
			return res[0].Interface(), err
		}
		return res[0].Interface(), nil
	}
}
