package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"image/png"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"bridgedeck/gateway/internal/gateway"
	"bridgedeck/gateway/internal/keys"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
	"github.com/tailscale/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed logo.png
var logoPNG []byte

// Icons in winres/winres.json.
const (
	iconApp = iota + 1
	iconOK
	iconWarning
	iconError
)

var (
	dark   = walk.RGB(27, 28, 34)
	orange = walk.RGB(249, 115, 22)
	green  = walk.RGB(22, 140, 62)
	amber  = walk.RGB(180, 95, 0)
	red    = walk.RGB(200, 35, 35)
	gray   = walk.RGB(110, 110, 118)
)

func main() {
	// Only Windows' own libraries: never a file left beside this program, for example in Downloads.
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return
	}
	if len(os.Args) > 1 && os.Args[1] == namesCommand {
		serveNames(os.Args[2:])
		return
	}
	o := parseOptions()
	log.SetFlags(0)
	lines := &journal{}
	log.SetOutput(lines)
	keepCrashes(filepath.Dir(o.path))
	show, first := singleInstance()
	if !first {
		return // the window already open comes to the front
	}
	if err := run(o, lines, show); err != nil {
		message(err.Error())
		os.Exit(1)
	}
}

func message(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	title, _ := windows.UTF16PtrFromString("BridgeDeck")
	windows.MessageBox(0, t, title, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}

// keepCrashes saves the details of a crash: a program with windows has no terminal.
func keepCrashes(dir string) {
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, "errore.txt")
	if i, err := os.Stat(path); err == nil && i.Size() > 0 {
		os.Rename(path, filepath.Join(dir, "errore-precedente.txt"))
		log.Print("L'ultima volta BridgeDeck si è chiuso per un errore. Dettagli in ", filepath.Join(dir, "errore-precedente.txt"))
	}
	if f, err := os.Create(path); err == nil {
		debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close()
	}
}

// singleInstance returns an event signaled when BridgeDeck is opened again.
func singleInstance() (windows.Handle, bool) {
	name, _ := windows.UTF16PtrFromString(`Local\BridgeDeck.Show`)
	h, err := windows.CreateEvent(nil, 0, 0, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(0xffffffff) // any process
		windows.SetEvent(h)
		return 0, false
	}
	return h, true
}

type window struct {
	page    *page // the graphic window
	plain   bool  // use the standard controls instead
	opening bool
	app     *walk.Application
	started time.Time
	b       *bridge
	lines   *journal
	logPos  int
	icons   [iconError + 1]*walk.Icon
	bold    Font

	main                        *walk.MainWindow
	tray                        *walk.NotifyIcon
	title, vpn, vpnDetail, macs *walk.Label
	networks, journal           *walk.TextEdit
	firewallRow                 *walk.Composite
	table                       *walk.TableView
	unpair                      *walk.PushButton
	autostart                   *walk.CheckBox
	model                       *macModel
	exiting, explained          bool
	last                        snapshot
	names                       *pcNames
	installed                   atomic.Pointer[map[string]string] // VPN programs

	code                         *walk.MainWindow
	codeText, codeMac, codeError *walk.Label
	codeTimer                    *time.Timer
}

func run(o options, lines *journal, show windows.Handle) error {
	app, err := walk.InitApp()
	if err != nil {
		return err
	}
	w := &window{app: app, started: time.Now(), lines: lines, model: &macModel{}, bold: Font{Family: "Segoe UI", PointSize: 10, Bold: true}}
	for i := iconApp; i <= iconError; i++ {
		if w.icons[i], err = walk.NewIconFromResourceId(i); err != nil {
			return fmt.Errorf("icona %d: %w", i, err)
		}
	}
	if w.b, err = startBridge(o, func(e gateway.PairEvent) { app.Synchronize(func() { w.pairing(e) }) }); err != nil {
		return err
	}
	defer w.close()
	if err := w.createTray(); err != nil {
		return fmt.Errorf("icona vicino all'orologio: %w", err)
	}
	if !o.hidden {
		app.Synchronize(w.open)
	}
	go func() {
		for {
			if _, err := windows.WaitForSingleObject(show, windows.INFINITE); err != nil {
				return
			}
			app.Synchronize(w.open)
		}
	}()
	w.names = &pcNames{hosts: w.b.gw.Hosts}
	go w.names.run()
	go w.watch()
	app.Run()
	return nil
}

// close stops the bridge, waiting a little for it to finish.
func (w *window) close() {
	if w.tray != nil {
		w.tray.Dispose()
	}
	w.b.stop()
	select {
	case <-w.b.done:
	case <-time.After(3 * time.Second):
	}
}

// open shows the window, creating it the first time.
func (w *window) open() {
	if w.opening {
		return // creating the page handles other events meanwhile
	}
	if w.page == nil && w.main == nil {
		w.opening = true
		err := errors.New("scelta")
		if !w.plain {
			if err = w.createPage(); err != nil {
				log.Print("Uso la finestra semplice: ", err, ".")
			}
		}
		if err != nil {
			err = w.createPlain()
		}
		w.opening = false
		if err != nil {
			message("Il ponte funziona, ma non riesco ad aprire la finestra.\n\n" + err.Error())
			return
		}
		w.last = snapshot{} // show everything in the new window
		w.refresh(w.take())
	}
	hwnd := w.handle()
	if win.IsIconic(hwnd) {
		win.ShowWindow(hwnd, win.SW_RESTORE)
	}
	if w.page != nil {
		win.ShowWindow(hwnd, win.SW_SHOW)
		w.page.web.Resize()
	} else {
		w.main.Show()
	}
	win.SetForegroundWindow(hwnd)
}

// handle returns the main window, or 0.
func (w *window) handle() win.HWND {
	switch {
	case w.page != nil:
		return w.page.host.hwnd
	case w.main != nil:
		return w.main.Handle()
	}
	return 0
}

// hideMain runs when the window is closed: the bridge stays on.
func (w *window) hideMain() {
	win.ShowWindow(w.handle(), win.SW_HIDE)
	if !w.explained {
		w.explained = true
		w.tray.ShowInfo("BridgeDeck resta attivo", "Lo ritrovi qui, vicino all'orologio. Per fermarlo usa Spegni il ponte.")
	}
}

// confirm asks a question over the window.
func (w *window) confirm(text string) bool {
	t, _ := windows.UTF16PtrFromString(text)
	title, _ := windows.UTF16PtrFromString("BridgeDeck")
	return win.MessageBox(w.handle(), t, title, win.MB_YESNO|win.MB_ICONWARNING|win.MB_SETFOREGROUND) == win.IDYES
}

// createPlain makes a window with the standard Windows controls.
func (w *window) createPlain() error {
	img, err := png.Decode(bytes.NewReader(logoPNG))
	if err != nil {
		return err
	}
	logo, err := walk.NewBitmapFromImage(img)
	if err != nil {
		return err
	}
	err = MainWindow{
		AssignTo: &w.main,
		Title:    "BridgeDeck",
		Icon:     w.icons[iconApp],
		MinSize:  Size{Width: 560, Height: 560},
		Size:     Size{Width: 640, Height: 680},
		Visible:  false,
		Font:     Font{Family: "Segoe UI", PointSize: 9},
		Layout:   VBox{MarginsZero: true, SpacingZero: true},
		Children: []Widget{
			Composite{
				Background: SolidColorBrush{Color: dark},
				Layout:     HBox{Margins: Margins{Left: 18, Top: 14, Right: 18, Bottom: 14}, Spacing: 14},
				Children: []Widget{
					ImageView{Image: logo, Mode: ImageViewModeZoom, MinSize: Size{Width: 52, Height: 52}, MaxSize: Size{Width: 52, Height: 52},
						Background: SolidColorBrush{Color: dark}},
					Composite{
						Background: SolidColorBrush{Color: dark},
						Layout:     VBox{MarginsZero: true, Spacing: 2},
						Children: []Widget{
							Label{Text: "BridgeDeck", TextColor: walk.RGB(255, 255, 255), Font: Font{Family: "Segoe UI", PointSize: 15, Bold: true},
								Background: SolidColorBrush{Color: dark}},
							Label{AssignTo: &w.title, Text: "Avvio…", TextColor: walk.RGB(215, 215, 222), Background: SolidColorBrush{Color: dark}},
						},
					},
					HSpacer{},
				},
			},
			Composite{Background: SolidColorBrush{Color: orange}, MinSize: Size{Height: 3}, MaxSize: Size{Height: 3}, Layout: HBox{MarginsZero: true}},
			Composite{
				Layout:        VBox{Margins: Margins{Left: 18, Top: 14, Right: 18, Bottom: 14}, Spacing: 8},
				StretchFactor: 1,
				Children: []Widget{
					Composite{
						AssignTo: &w.firewallRow,
						Visible:  false,
						Layout:   HBox{MarginsZero: true},
						Children: []Widget{
							Label{Text: "Windows potrebbe bloccare i Mac.", TextColor: red, Font: w.bold},
							HSpacer{},
							PushButton{Text: "Consenti", OnClicked: func() {
								w.allowFirewall()
							}},
						},
					},
					Label{AssignTo: &w.vpn, Text: "VPN", Font: w.bold},
					Label{AssignTo: &w.vpnDetail, TextColor: gray},
					TextEdit{AssignTo: &w.networks, ReadOnly: true, VScroll: true, MinSize: Size{Height: 48}, MaxSize: Size{Height: 48}},
					VSpacer{Size: 4},
					Label{AssignTo: &w.macs, Text: "Mac associati", Font: w.bold},
					TableView{
						AssignTo: &w.table, Model: w.model, MinSize: Size{Height: 90}, StretchFactor: 1,
						LastColumnStretched: true, NotSortableByHeaderClick: true,
						Columns: []TableViewColumn{{Title: "Mac", Width: 240}, {Title: "Stato", Width: 130}, {Title: "Associato il", Width: 120}},
						OnCurrentIndexChanged: func() {
							w.unpair.SetEnabled(w.table.CurrentIndex() >= 0)
						},
					},
					Composite{
						Layout: HBox{MarginsZero: true},
						Children: []Widget{
							HSpacer{},
							PushButton{AssignTo: &w.unpair, Text: "Scollega…", Enabled: false, OnClicked: w.unpairSelected},
						},
					},
					Label{Text: "Registro", Font: w.bold},
					TextEdit{AssignTo: &w.journal, ReadOnly: true, VScroll: true, MaxLength: 1 << 20, MinSize: Size{Height: 110}, StretchFactor: 2,
						Font: Font{Family: "Consolas", PointSize: 9}},
					Composite{
						Layout: HBox{MarginsZero: true},
						Children: []Widget{
							CheckBox{AssignTo: &w.autostart, Text: "Avvia con Windows", Checked: autostartEnabled(), OnClicked: func() {
								if err := setAutostart(w.autostart.Checked()); err != nil {
									w.autostart.SetChecked(autostartEnabled())
									message("Non riesco a cambiare l'avvio automatico.\n\n" + err.Error())
								}
							}},
							HSpacer{},
							PushButton{Text: "Copia registro", OnClicked: w.copyLog},
							PushButton{Text: "Spegni il ponte", OnClicked: w.exit},
						},
					},
				},
			},
		},
	}.Create()
	if err != nil {
		return err
	}
	w.main.SetExitOnClose(false)
	w.main.Closing().Attach(func(canceled *bool, _ walk.CloseReason) {
		if !w.exiting {
			*canceled = true
			w.hideMain()
		}
	})
	w.logPos = 0
	return nil
}

func (w *window) createTray() (err error) {
	if w.tray, err = walk.NewNotifyIcon(); err != nil {
		return err
	}
	w.tray.MouseUp().Attach(func(_, _ int, button walk.MouseButton) {
		if button == walk.LeftButton {
			w.open()
		}
	})
	w.tray.MessageClicked().Attach(w.open)
	for _, item := range []struct {
		text string
		do   func()
	}{{"Apri BridgeDeck", w.open}, {"Spegni il ponte", w.exit}} {
		a := walk.NewAction()
		a.SetText(item.text)
		a.Triggered().Attach(item.do)
		if err := w.tray.ContextMenu().Actions().Add(a); err != nil {
			return err
		}
	}
	w.last = snapshot{} // draw the icon too
	w.refresh(w.take())
	return w.tray.SetVisible(true)
}

func (w *window) exit() {
	if len(w.b.gw.Connected()) > 0 &&
		!w.confirm("C'è un Mac collegato: spegnendo il ponte non raggiungerà più il cliente.\n\nSpegnere?") {
		return
	}
	w.quit()
}

func (w *window) quit() {
	w.exiting = true
	w.app.Exit(0)
}

func (w *window) allowFirewall() {
	w.b.firewall.Store(true) // until Windows answers
	w.refresh(w.take())
	go w.b.allowFirewall()
}

func (w *window) copyLog() {
	all, _ := w.lines.since(0)
	walk.Clipboard().SetText(strings.Join(all, "\r\n"))
}

func (w *window) revoke(key keys.Key) {
	if err := w.b.gw.Revoke(key); err != nil {
		message("Non riesco a scollegarlo.\n\n" + err.Error())
		return
	}
	log.Print("Mac scollegato.")
	w.refresh(w.take())
}

// MARK: State

// snapshot is what the window shows. It is compared to redraw only changes.
type snapshot struct {
	nets           []string
	domain, client string
	vpns           []vpnRow
	hosts          []hostRow
	namesMissing   bool
	icon           int
	title          string
	vpn, vpnDetail string
	vpnOK          bool
	networks       string
	firewall       bool
	macs           string // for comparison
	rows           []macRow
}

func (s snapshot) key() string {
	return fmt.Sprint(s.icon, s.title, s.vpn, s.vpnDetail, s.networks, s.firewall, s.macs, s.vpns, s.hosts, s.namesMissing)
}

func (w *window) take() snapshot {
	v, online := w.b.gw.VPN(), w.b.gw.Connected()
	s := snapshot{firewall: w.b.firewall.Load(), vpnOK: v.Connected && len(v.Networks) > 0}
	on := w.b.gw.VPNs()
	if w.names != nil {
		s.namesMissing = w.names.missing.Load()
	}
	s.hosts = hostRows(w.b.gw.HostLists(), v)
	s.client = v.Client
	if v.SavedName != "" {
		s.client = v.SavedName
	}
	if m := w.installed.Load(); m != nil {
		s.vpns = vpnRows(*m, on, w.b.gw.Saved(), v.ID)
	}
	connected := 0
	for _, p := range w.b.gw.Peers() {
		r := macRow{key: p.Key, name: p.Name, online: online[p.Key], added: p.Added.Local().Format("02/01/2006")}
		if r.online {
			connected++
		}
		s.rows = append(s.rows, r)
	}
	s.macs = fmt.Sprint(s.rows)
	s.nets, s.domain = texts(v.Networks), v.Domain
	s.networks = strings.Join(s.nets, ",  ")
	switch {
	case s.vpnOK:
		s.vpn, s.vpnDetail = v.Client+" connesso", fmt.Sprintf("%d reti del cliente", len(v.Networks))
		if v.Domain != "" {
			s.vpnDetail += ", dominio " + v.Domain
		}
	case v.Connected:
		s.vpn, s.vpnDetail = v.Client+" connesso, ma non utilizzabile", "Manda tutto il traffico al cliente senza dire quali reti ha: non è ancora supportato."
	case len(on) > 0:
		s.vpn, s.vpnDetail = "Scegli quale VPN usare", "Usane una sola alla volta, così i clienti non si mescolano."
	default:
		s.vpn, s.vpnDetail = "Nessuna VPN connessa", "Connettila per raggiungere il cliente: BridgeDeck se ne accorge da solo."
	}
	stopped := false
	select {
	case <-w.b.done:
		stopped = true
	default:
	}
	switch {
	case !stopped && !w.b.gw.Online() && time.Since(w.started) < 5*time.Second:
		s.icon, s.title = iconWarning, "Avvio…"
	case stopped || !w.b.gw.Online():
		s.icon, s.title = iconError, "Il ponte non è attivo"
	case !s.vpnOK:
		s.icon, s.title = iconWarning, s.vpn
	case !s.firewall:
		s.icon, s.title = iconWarning, "Windows potrebbe bloccare i Mac"
	case connected == 1:
		s.icon, s.title = iconOK, "Tutto a posto, 1 Mac collegato"
	case connected > 1:
		s.icon, s.title = iconOK, fmt.Sprintf("Tutto a posto, %d Mac collegati", connected)
	case len(s.rows) == 0:
		s.icon, s.title = iconOK, fmt.Sprintf("Pronto. Sul Mac premi Associa e scegli \"%s\"", w.b.name)
	default:
		s.icon, s.title = iconOK, "Pronto, in attesa dei Mac"
	}
	return s
}

func texts(nets []netip.Prefix) (out []string) {
	for _, n := range nets {
		out = append(out, n.String())
	}
	return
}

func (w *window) watch() {
	for i := 0; ; i++ {
		if i%30 == 0 { // a program may have been installed
			m := installedVPNs()
			w.installed.Store(&m)
		}
		s := w.take() // away from the window's thread
		w.app.Synchronize(func() { w.refresh(s) })
		time.Sleep(time.Second)
	}
}

func (w *window) refresh(s snapshot) {
	if w.page != nil {
		w.page.showLog(w.lines)
	} else if w.main != nil {
		w.refreshLog()
	}
	if s.key() == w.last.key() {
		return
	}
	old := w.last
	w.last = s
	if w.page != nil {
		w.page.show(w.b.name, s)
	} else if w.main != nil {
		w.refreshPlain(s, old)
	}
	if w.tray != nil {
		w.tray.SetIcon(w.icons[s.icon])
		w.tray.SetToolTip("BridgeDeck: " + s.title)
		if s.icon != iconOK && old.icon == iconOK {
			w.tray.ShowWarning("BridgeDeck", s.title)
		}
	}
}

func (w *window) refreshLog() {
	if lines, pos := w.lines.since(w.logPos); len(lines) > 0 {
		w.logPos = pos
		if w.journal.TextLength() > 100_000 {
			all, _ := w.lines.since(0)
			w.journal.SetText("")
			lines = all
		}
		from, to := w.journal.TextSelection()
		w.journal.AppendText(strings.Join(lines, "\r\n") + "\r\n")
		if from == to { // follow the last line, unless someone is selecting text
			end := w.journal.TextLength()
			w.journal.SetTextSelection(end, end)
			w.journal.ScrollToCaret()
		}
	}
}

func (w *window) refreshPlain(s, old snapshot) {
	w.title.SetText(s.title)
	w.vpn.SetText(s.vpn)
	if s.vpnOK {
		w.vpn.SetTextColor(green)
	} else {
		w.vpn.SetTextColor(amber)
	}
	w.vpnDetail.SetText(s.vpnDetail)
	if s.networks != old.networks {
		w.networks.SetText(s.networks)
	}
	w.firewallRow.SetVisible(!s.firewall)
	if s.macs != old.macs {
		w.model.set(s.rows)
		w.macs.SetText("Mac associati")
		if len(s.rows) == 0 {
			w.macs.SetText("Nessun Mac associato")
		}
		w.unpair.SetEnabled(w.table.CurrentIndex() >= 0)
	}
}

// MARK: Macs

type macRow struct {
	key         keys.Key
	name, added string
	online      bool
}

type macModel struct {
	walk.TableModelBase
	rows []macRow
}

func (m *macModel) RowCount() int { return len(m.rows) }

func (m *macModel) Value(row, col int) any {
	r := m.rows[row]
	switch {
	case col == 0:
		return r.name
	case col == 2:
		return r.added
	case r.online:
		return "Collegato"
	}
	return "Non collegato"
}

func (m *macModel) set(rows []macRow) {
	same := len(rows) == len(m.rows)
	m.rows = rows
	if same && len(rows) > 0 {
		m.PublishRowsChanged(0, len(rows)-1) // keeps the selection
	} else {
		m.PublishRowsReset()
	}
}

func (w *window) unpairSelected() {
	i := w.table.CurrentIndex()
	if i < 0 || i >= len(w.model.rows) {
		return
	}
	r := w.model.rows[i]
	if !w.confirm(fmt.Sprintf("Scollegare \"%s\"?\n\nPer collegarsi di nuovo dovrà ripetere l'associazione.", r.name)) {
		return
	}
	w.revoke(r.key)
}

// MARK: Pairing

func (w *window) pairing(e gateway.PairEvent) {
	if e.Code != "" {
		w.open()
	}
	if w.page != nil && e.Code != "" {
		w.page.showCode(&e)
		// To the front, then back to a normal window.
		for _, order := range []win.HWND{win.HWND_TOPMOST, win.HWND_NOTOPMOST} {
			win.SetWindowPos(w.handle(), order, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_SHOWWINDOW)
		}
		return
	}
	if e.Code == "" {
		if w.page != nil {
			w.page.showCode(nil)
		}
		w.closeCode()
		if w.tray != nil {
			if e.Paired {
				w.tray.ShowInfo("BridgeDeck", e.Message)
			} else {
				w.tray.ShowWarning("BridgeDeck", e.Message)
			}
		}
		return
	}
	if w.code == nil {
		if err := w.createCode(); err != nil {
			w.closeCode()
			message(fmt.Sprintf("Il Mac \"%s\" vuole collegarsi. Codice: %s", e.Mac, e.Code))
			return
		}
	}
	w.codeMac.SetText(fmt.Sprintf("\"%s\" vuole collegarsi", e.Mac))
	w.codeText.SetText(e.Code)
	w.codeError.SetText(e.Message)
	w.code.Show()
	win.SetWindowPos(w.code.Handle(), win.HWND_TOPMOST, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_SHOWWINDOW)
	win.SetForegroundWindow(w.code.Handle())
	if w.codeTimer != nil {
		w.codeTimer.Stop()
	}
	w.codeTimer = time.AfterFunc(10*time.Minute, func() { w.app.Synchronize(w.closeCode) })
}

func (w *window) createCode() error {
	err := MainWindow{
		AssignTo:        &w.code,
		Title:           "BridgeDeck, nuovo Mac",
		Icon:            w.icons[iconApp],
		Size:            Size{Width: 440, Height: 270},
		MinSize:         Size{Width: 440, Height: 270},
		Visible:         false,
		DisableMaximize: true,
		DisableMinimize: true,
		DisableResizing: true,
		Font:            Font{Family: "Segoe UI", PointSize: 10},
		Layout:          VBox{Margins: Margins{Left: 24, Top: 20, Right: 24, Bottom: 18}, Spacing: 8},
		Children: []Widget{
			Label{AssignTo: &w.codeMac, Font: Font{Family: "Segoe UI", PointSize: 12, Bold: true}, TextAlignment: AlignCenter},
			Label{Text: "Se sei tu, scrivi questo codice sul Mac:", TextColor: gray, TextAlignment: AlignCenter},
			Label{AssignTo: &w.codeText, Font: Font{Family: "Consolas", PointSize: 32, Bold: true}, TextColor: orange, TextAlignment: AlignCenter},
			Label{AssignTo: &w.codeError, TextColor: red, TextAlignment: AlignCenter},
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				HSpacer{}, PushButton{Text: "Chiudi", OnClicked: func() { w.code.Hide() }}, HSpacer{},
			}},
		},
	}.Create()
	if err != nil {
		return err
	}
	w.code.SetExitOnClose(false)
	w.code.Closing().Attach(func(canceled *bool, _ walk.CloseReason) {
		*canceled = true
		w.code.Hide()
	})
	// In the middle of the main screen.
	b := w.code.BoundsPixels()
	x := (int(win.GetSystemMetrics(win.SM_CXSCREEN)) - b.Width) / 2
	y := (int(win.GetSystemMetrics(win.SM_CYSCREEN)) - b.Height) / 3
	win.SetWindowPos(w.code.Handle(), 0, int32(x), int32(y), 0, 0, win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE)
	return nil
}

func (w *window) closeCode() {
	if w.code != nil {
		w.code.Hide()
	}
}

// MARK: Start with Windows

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func autostartCommand() string {
	exe, _ := os.Executable()
	return `"` + exe + `" -avvio`
}

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("BridgeDeck")
	return err == nil && strings.EqualFold(v, autostartCommand())
}

func setAutostart(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue("BridgeDeck", autostartCommand())
	}
	if err := k.DeleteValue("BridgeDeck"); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
