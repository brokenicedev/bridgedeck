package netcard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"bridgedeck/gateway/internal/client"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

const script = `on run argv
do shell script (quoted form of item 1 of argv) & " " & (item 2 of argv) & " " & (quoted form of item 3 of argv) with prompt (item 4 of argv) with administrator privileges
end run`

// Card is the interface seen by the engine.
type Card struct {
	Name string
	File *os.File // utun descriptor

	conn    *net.UnixConn
	in      *bufio.Reader
	ip, gw  netip.Addr
	last    client.Routes
	applied time.Time
	cancel  context.CancelFunc
}

// helperWait is how long the app's helper may take to start.
const helperWait = 8 * time.Second

// Open creates the interface. If ask is not nil, it first gives the app the socket
// where its system helper must connect; otherwise, or if nobody comes, macOS asks
// for the administrator password.
func Open(ctx context.Context, prompt string, ask func(socket string), ip, gw netip.Addr) (*Card, error) {
	if ask != nil {
		if card, err := viaApp(ctx, ask, helperWait, ip, gw); err == nil || ctx.Err() != nil {
			return card, err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return open(ctx, ip, gw, func(ctx context.Context, socket string) error {
		out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, exe, Command, socket, prompt).CombinedOutput()
		if strings.Contains(string(out), "(-128)") {
			return ErrDenied
		}
		if err != nil {
			return errors.New(strings.TrimSpace(string(out)) + " " + err.Error())
		}
		return errors.New("the network helper stopped")
	})
}

func viaApp(ctx context.Context, ask func(socket string), wait time.Duration, ip, gw netip.Addr) (*Card, error) {
	return open(ctx, ip, gw, func(ctx context.Context, socket string) error {
		ask(socket)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		return errors.New("the system helper did not answer")
	})
}

func open(parent context.Context, ip, gw netip.Addr, launch func(ctx context.Context, socket string) error) (*Card, error) {
	dir, err := os.MkdirTemp("/tmp", "bridgedeck") // socket paths must be short; only this user can enter
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "s")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(parent)
	failed := make(chan error, 1)
	go func() {
		failed <- launch(ctx, socket)
		l.Close()
	}()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	conn, err := l.AcceptUnix()
	if err != nil {
		cancel()
		return nil, <-failed
	}
	c := &Card{conn: conn, ip: ip, gw: gw, cancel: cancel}
	if err := c.receive(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Card) receive() error {
	c.conn.SetDeadline(time.Now().Add(15 * time.Second))
	buf, oob := make([]byte, 4096), make([]byte, 128)
	n, oobn, _, _, err := c.conn.ReadMsgUnix(buf, oob)
	if err != nil {
		return err
	}
	var hello reply
	if err := json.Unmarshal(buf[:n], &hello); err != nil {
		return err
	}
	if hello.Error != "" {
		return errors.New(hello.Error)
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(msgs) == 0 {
		return errors.New("the network helper sent no interface")
	}
	fds, err := unix.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) != 1 {
		return errors.New("the network helper sent no interface")
	}
	unix.CloseOnExec(fds[0])
	if err := unix.SetNonblock(fds[0], true); err != nil {
		return err
	}
	c.Name, c.File, c.in = hello.Interface, os.NewFile(uintptr(fds[0]), hello.Interface), bufio.NewReader(c.conn)
	return nil
}

// Set installs the routes. It does nothing if they are the same as recently.
// gone means that the helper is not there anymore.
func (c *Card) Set(r client.Routes) (gone bool, err error) {
	if reflect.DeepEqual(r, c.last) && time.Since(c.applied) < 30*time.Second {
		// Still notice a helper that ended.
		c.conn.SetReadDeadline(time.Now().Add(time.Millisecond))
		if _, err := c.in.Peek(1); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			return true, err
		}
		return false, nil
	}
	c.conn.SetDeadline(time.Now().Add(30 * time.Second))
	if err := json.NewEncoder(c.conn).Encode(request{c.ip, c.gw, r}); err != nil {
		return true, err
	}
	line, err := c.in.ReadBytes('\n')
	if err != nil {
		return true, err
	}
	var out reply
	if err := json.Unmarshal(line, &out); err != nil {
		return true, err
	}
	c.last, c.applied = r, time.Now()
	if out.Error != "" {
		return false, errors.New(out.Error)
	}
	return false, nil
}

// Close makes the helper undo everything, and waits for it a little.
func (c *Card) Close() {
	c.conn.CloseWrite()
	c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for b := make([]byte, 256); ; {
		if _, err := c.conn.Read(b); err != nil {
			break
		}
	}
	c.conn.Close()
	c.cancel()
}

// OtherRoutes lists the networks this Mac already reaches without the interface
// except: its own local networks and those of other VPNs.
func OtherRoutes(except string) []netip.Prefix {
	out := localNets(except)
	own := -1
	if i, err := net.InterfaceByName(except); err == nil {
		own = i.Index
	}
	for _, r := range routeTable() {
		if r.Index == own || r.Flags&(unix.RTF_HOST|unix.RTF_IFSCOPE|unix.RTF_WASCLONED) != 0 || len(r.Addrs) < 3 {
			continue
		}
		dst, ok1 := r.Addrs[0].(*route.Inet4Addr)
		mask, ok2 := r.Addrs[2].(*route.Inet4Addr)
		if !ok1 || !ok2 {
			continue
		}
		bits, size := net.IPMask(mask.IP[:]).Size()
		if p := netip.PrefixFrom(netip.AddrFrom4(dst.IP), bits); size == 32 && bits > 0 && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func localNets(except string) (out []netip.Prefix) {
	all, _ := net.Interfaces()
	for _, i := range all {
		if i.Name == except || i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !p.Addr().IsLinkLocalUnicast() {
				out = append(out, p)
			}
		}
	}
	return
}

// Infrastructure lists the routers and DNS servers this Mac uses now.
func Infrastructure() []netip.Addr {
	out := routers()
	dns, _ := command("", "/usr/sbin/scutil", "--dns")
	for line := range strings.Lines(dns) {
		if k, v, ok := strings.Cut(line, " : "); ok && strings.Contains(k, "nameserver[") {
			if ip, err := netip.ParseAddr(strings.TrimSpace(v)); err == nil && ip.Is4() && !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	return out
}

// routers returns every default router.
func routers() (out []netip.Addr) {
	for _, r := range routeTable() {
		if r.Flags&unix.RTF_GATEWAY == 0 || len(r.Addrs) < 2 {
			continue
		}
		dst, ok1 := r.Addrs[0].(*route.Inet4Addr)
		gw, ok2 := r.Addrs[1].(*route.Inet4Addr)
		if !ok1 || !ok2 || dst.IP != [4]byte{} {
			continue
		}
		if ip := netip.AddrFrom4(gw.IP); !slices.Contains(out, ip) {
			out = append(out, ip)
		}
	}
	return
}

// routeTable returns the active IPv4 routes.
func routeTable() (out []*route.RouteMessage) {
	rib, err := route.FetchRIB(unix.AF_INET, route.RIBTypeRoute, 0)
	if err != nil {
		return
	}
	msgs, _ := route.ParseRIB(route.RIBTypeRoute, rib)
	for _, m := range msgs {
		if r, ok := m.(*route.RouteMessage); ok && r.Flags&unix.RTF_UP != 0 {
			out = append(out, r)
		}
	}
	return
}
