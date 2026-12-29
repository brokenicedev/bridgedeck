package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bridgedeck/gateway/internal/gateway"
	"bridgedeck/gateway/internal/keys"

	"github.com/jchv/go-webview2/pkg/edge"
	"github.com/jchv/go-webview2/webviewloader"
	"github.com/tailscale/win"
)

//go:embed page.html
var pageHTML string

// page shows page.html with the Edge component of Windows.
type page struct {
	notes  string // file with the steps, to understand a window that stays blank
	host   *host
	web    *edge.Chromium
	ready  bool
	logPos int
	code   *gateway.PairEvent
}

type pageMac struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Added  string `json:"added"`
	Online bool   `json:"online"`
}

// createPage opens a window with the page. On error the caller uses the plain window.
//
// The component can end the whole program when it fails, so a file marks the
// attempt: if it is still there at the next start, the plain window is used.
func (w *window) createPage() (err error) {
	base, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return err
	}
	dir := filepath.Join(base, "BridgeDeck")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	marker, build := filepath.Join(dir, "finestra-in-prova"), buildID()
	if old, err := os.ReadFile(marker); err == nil && string(old) == build {
		return errors.New("l'ultima volta la finestra grafica non si è aperta")
	}
	if err := os.WriteFile(marker, []byte(build), 0o600); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(marker) // an orderly refusal: try again next time
		}
	}()
	version, err := webviewloader.GetInstalledVersion()
	if err != nil || version == "" {
		return fmt.Errorf("componente Edge WebView2 non disponibile (%v)", err)
	}
	// This page needs no graphics card; drivers and hidden window detection can leave it blank.
	os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--disable-gpu --disable-features=CalculateNativeWinOcclusion")

	h, err := newHost("BridgeDeck", 780, 780)
	if err != nil {
		return err
	}
	p := &page{notes: filepath.Join(dir, "finestra.txt"), host: h, web: edge.NewChromium()}
	os.Remove(p.notes)
	p.note("WebView2 " + version)
	p.web.DataPath = filepath.Join(dir, "WebView")
	p.web.MessageCallback = func(m string) {
		// Not from inside the component's own callback.
		w.app.Synchronize(func() { w.pageMessage(p, m, marker) })
	}
	h.close = w.hideMain
	h.resized = p.web.Resize
	h.moved = func() { p.web.NotifyParentWindowPositionChanged() }
	h.activated = p.web.Focus
	// The component wants a window already on screen.
	win.ShowWindow(h.hwnd, win.SW_SHOW)
	win.UpdateWindow(h.hwnd)
	if !p.web.Embed(uintptr(h.hwnd)) {
		h.destroy()
		return errors.New("il componente Edge WebView2 non parte")
	}
	p.web.Resize()
	p.note(fmt.Sprint("componente creato, visibile: ", p.web.Show()))
	if s, err := p.web.GetSettings(); err == nil {
		s.PutAreDevToolsEnabled(false)
		s.PutAreDefaultContextMenusEnabled(false)
		s.PutIsStatusBarEnabled(false)
		s.PutIsZoomControlEnabled(false)
	}
	w.page = p
	logo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(logoPNG)
	p.web.NavigateToString(strings.Replace(pageHTML, "{{LOGO}}", logo, 1))
	time.AfterFunc(8*time.Second, func() {
		w.app.Synchronize(func() {
			if p.ready || w.exiting {
				return
			}
			log.Printf("La finestra grafica non risponde (WebView2 %s): passo a quella semplice.", version)
			code := p.code
			w.page = nil
			p.host.destroy()
			w.plain = true
			w.open()
			if code != nil {
				w.pairing(*code)
			}
		})
	})
	return nil
}

func (p *page) note(text string) {
	if f, err := os.OpenFile(p.notes, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintf(f, "%s  %s\r\n", time.Now().Format("15:04:05.000"), text)
		f.Close()
	}
}

func buildID() string {
	exe, _ := os.Executable()
	if i, err := os.Stat(exe); err == nil {
		return fmt.Sprint(i.Size(), i.ModTime().UnixNano())
	}
	return ""
}

// call runs a function of the page. JSON is also valid JavaScript.
func (p *page) call(function string, args ...any) {
	if !p.ready {
		return
	}
	var list []string
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return
		}
		list = append(list, string(b))
	}
	p.web.Eval(function + "(" + strings.Join(list, ",") + ")")
}

func (p *page) show(name string, s snapshot) {
	macs := []pageMac{}
	for _, r := range s.rows {
		macs = append(macs, pageMac{r.key.Hex(), r.name, r.added, r.online})
	}
	detail := s.domain
	label := s.client
	if label == "" {
		label = "VPN"
	}
	if !s.vpnOK {
		detail = s.vpn
	}
	vpns := s.vpns
	if vpns == nil {
		vpns = []vpnRow{}
	}
	p.call("update", map[string]any{
		"name": name, "title": s.title, "level": map[int]string{iconOK: "ok", iconWarning: "warning", iconError: "error"}[s.icon],
		"vpnOK": s.vpnOK, "vpnDetail": detail, "vpnLabel": label, "vpns": vpns, "hosts": s.hosts, "namesMissing": s.namesMissing, "networks": s.nets, "macs": macs, "firewall": s.firewall, "autostart": autostartEnabled(),
	})
}

func (p *page) showLog(j *journal) {
	if !p.ready {
		return
	}
	if lines, pos := j.since(p.logPos); len(lines) > 0 {
		p.logPos = pos
		p.call("addLog", lines, false)
	}
}

func (p *page) showCode(e *gateway.PairEvent) {
	p.code = e
	if e == nil {
		p.call("showCode", nil)
		return
	}
	p.call("showCode", map[string]any{"mac": e.Mac, "code": e.Code, "message": e.Message, "expires": e.Expires.UnixMilli()})
}

// pageMessage handles what the person does in the page.
func (w *window) pageMessage(p *page, text, marker string) {
	var m struct{ Do, Arg string }
	if w.page != p || json.Unmarshal([]byte(text), &m) != nil {
		return
	}
	switch m.Do {
	case "ready":
		os.Remove(marker)
		p.note("pagina pronta")
		w.page.ready, w.page.logPos = true, 0
		w.page.show(w.b.name, w.take())
		w.page.showLog(w.lines)
		if c := w.page.code; c != nil && time.Now().Before(c.Expires) {
			w.page.showCode(c)
		}
	case "painted":
		p.note("disegnata " + m.Arg)
	case "firewall":
		w.allowFirewall()
	case "vpn-open":
		if list := w.installed.Load(); list != nil && (*list)[m.Arg] != "" {
			if err := openVPN((*list)[m.Arg]); err != nil {
				log.Print("Non riesco ad aprire la VPN: ", err)
			}
		}
	case "vpn-save", "hosts-save":
		var v struct{ ID, Saved, Name, Text string }
		if json.Unmarshal([]byte(m.Arg), &v) != nil {
			return
		}
		var err error
		if m.Do == "vpn-save" {
			err = w.b.gw.SaveVPN(v.ID, v.Saved, v.Name)
		} else {
			err = w.b.gw.SaveHosts(v.ID, v.Name, v.Text)
		}
		problem := ""
		if err != nil {
			problem = err.Error()
		}
		p.call("editDone", problem)
		w.refresh(w.take())
	case "hosts-on", "hosts-off":
		if err := w.b.gw.UseHosts(m.Arg, m.Do == "hosts-on"); err != nil {
			p.show(w.b.name, w.take()) // the switch goes back
			message(err.Error())
			return
		}
		w.refresh(w.take())
	case "names-retry":
		w.names.retry.Store(true)
	case "hosts-delete":
		if err := w.b.gw.DeleteHosts(m.Arg); err != nil {
			log.Print("Non riesco a eliminare i nomi: ", err)
		}
		w.refresh(w.take())
	case "vpn-delete":
		if err := w.b.gw.DeleteVPN(m.Arg); err != nil {
			log.Print("Non riesco a eliminare la VPN salvata: ", err)
		}
		w.refresh(w.take())
	case "hosts-import":
		b, err := os.ReadFile(hostsPath())
		if err != nil {
			log.Print("Non riesco a leggere il file hosts: ", err)
		}
		p.call("importHosts", gateway.ImportHosts(string(withoutBlock(b))))
	case "vpn-use":
		if err := w.b.gw.UseVPN(m.Arg); err != nil {
			log.Print("Non riesco a cambiare VPN: ", err)
		}
		w.refresh(w.take())
	case "autostart":
		if err := setAutostart(m.Arg == "on"); err != nil {
			log.Print("Non riesco a cambiare l'avvio automatico: ", err)
		}
		w.page.show(w.b.name, w.take())
	case "copy":
		w.copyLog()
	case "unpair":
		if key, err := keys.ParseHex(m.Arg); err == nil {
			w.revoke(key)
		}
	case "quit":
		w.quit()
	}
}
