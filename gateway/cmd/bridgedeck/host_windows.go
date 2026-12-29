package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"github.com/tailscale/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// host is an empty window that only holds the Edge component. The component
// must fill a window of its own: inside the library's windows it stays blank.
type host struct {
	hwnd             win.HWND
	resized, moved   func()
	activated, close func()
}

var hosts = map[win.HWND]*host{} // used only by the window's thread

func newHost(title string, width, height int32) (*host, error) {
	class, _ := windows.UTF16PtrFromString("BridgeDeckWindow")
	name, _ := windows.UTF16PtrFromString(title)
	instance := win.GetModuleHandle(nil)
	resource := win.MAKEINTRESOURCE(iconApp)
	icon := func(cx, cy int32) win.HICON {
		return win.HICON(win.LoadImage(instance, resource, win.IMAGE_ICON, win.GetSystemMetrics(cx), win.GetSystemMetrics(cy), win.LR_SHARED))
	}
	dark, color := pageColor()
	brush, _, _ := windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(uintptr(color))
	wc := win.WNDCLASSEX{
		LpfnWndProc: syscall.NewCallback(hostProc), HInstance: instance, LpszClassName: class,
		HIcon: icon(win.SM_CXICON, win.SM_CYICON), HIconSm: icon(win.SM_CXSMICON, win.SM_CYSMICON),
		HCursor:       win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_ARROW)),
		HbrBackground: win.HBRUSH(brush),
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		return nil, errors.New("RegisterClassEx")
	}
	hwnd := win.CreateWindowEx(0, class, name, win.WS_OVERLAPPEDWINDOW|win.WS_CLIPCHILDREN,
		win.CW_USEDEFAULT, win.CW_USEDEFAULT, width, height, 0, 0, instance, nil)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowEx: %d", win.GetLastError())
	}
	h := &host{hwnd: hwnd}
	hosts[hwnd] = h
	paintTitleBar(hwnd, dark, color)
	// Now the screen is known: apply its scale and center the window.
	dpi := int32(win.GetDpiForWindow(hwnd))
	width, height = width*dpi/96, height*dpi/96
	height = min(height, win.GetSystemMetrics(win.SM_CYSCREEN)*85/100)
	x, y := (win.GetSystemMetrics(win.SM_CXSCREEN)-width)/2, (win.GetSystemMetrics(win.SM_CYSCREEN)-height)/3
	win.SetWindowPos(hwnd, 0, max(x, 0), max(y, 0), width, height, win.SWP_NOZORDER|win.SWP_NOACTIVATE)
	return h, nil
}

func (h *host) destroy() {
	delete(hosts, h.hwnd)
	win.DestroyWindow(h.hwnd)
}

func hostProc(hwnd win.HWND, msg uint32, wp, lp uintptr) uintptr {
	h := hosts[hwnd]
	if h == nil {
		return win.DefWindowProc(hwnd, msg, wp, lp)
	}
	call := func(f func()) {
		if f != nil {
			f()
		}
	}
	switch msg {
	case win.WM_SIZE:
		call(h.resized)
		return 0
	case win.WM_MOVE:
		call(h.moved)
		return 0
	case win.WM_ACTIVATE:
		if wp&0xffff != 0 {
			call(h.activated)
		}
		return 0
	case win.WM_CLOSE:
		call(h.close)
		return 0
	case win.WM_GETMINMAXINFO:
		dpi := int32(win.GetDpiForWindow(hwnd))
		(*win.MINMAXINFO)(unsafe.Pointer(lp)).PtMinTrackSize = win.POINT{X: 600 * dpi / 96, Y: 480 * dpi / 96}
		return 0
	case win.WM_DPICHANGED:
		r := (*win.RECT)(unsafe.Pointer(lp))
		win.SetWindowPos(hwnd, 0, r.Left, r.Top, r.Right-r.Left, r.Bottom-r.Top, win.SWP_NOZORDER|win.SWP_NOACTIVATE)
		return 0
	}
	return win.DefWindowProc(hwnd, msg, wp, lp)
}

// pageColor returns the background of page.html as 0xBBGGRR.
func pageColor() (dark bool, color uint32) {
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if light, _, err := k.GetIntegerValue("AppsUseLightTheme"); err == nil && light == 0 {
			return true, 0x221c1b
		}
	}
	return false, 0xf1f3f5
}

// paintTitleBar continues the page's color in the title bar (Windows 11).
func paintTitleBar(hwnd win.HWND, dark bool, color uint32) {
	set := windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	if set.Find() != nil {
		return
	}
	var mode uint32
	if dark {
		mode = 1
	}
	set.Call(uintptr(hwnd), 20, uintptr(unsafe.Pointer(&mode)), 4)  // immersive dark mode
	set.Call(uintptr(hwnd), 35, uintptr(unsafe.Pointer(&color)), 4) // caption color
}
