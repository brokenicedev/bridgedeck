package netcard

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun"
)

// Serve is the helper. It runs as root until the engine closes the socket.
func Serve(socket string) error {
	syscall.Setgid(0)
	if err := syscall.Setuid(0); err != nil { // /sbin/route checks the real user
		return err
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer conn.Close()
	refuse := func(err error) error {
		json.NewEncoder(conn).Encode(reply{Error: err.Error()})
		return err
	}
	dev, err := tun.CreateTUN("utun", 1280)
	if err != nil {
		return refuse(err)
	}
	defer dev.Close()
	go func() { // unread events would block the device
		for range dev.Events() {
		}
	}()
	name, err := dev.Name()
	if err != nil {
		return refuse(err)
	}
	hello, _ := json.Marshal(reply{Interface: name})
	if _, _, err := conn.WriteMsgUnix(append(hello, '\n'), unix.UnixRights(int(dev.File().Fd())), nil); err != nil {
		return err
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() { <-stop; conn.Close() }()
	signal.Ignore(syscall.SIGPIPE)

	s := &system{utun: name, run: command}
	defer s.undo()
	serve(conn, s)
	return nil
}

// serve applies the requests on conn until it closes.
func serve(conn net.Conn, s *system) {
	in := bufio.NewScanner(conn)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		var r request
		err := json.Unmarshal(in.Bytes(), &r)
		if err == nil {
			err = s.apply(r)
		}
		var out reply
		if err != nil {
			out.Error = err.Error()
		}
		json.NewEncoder(conn).Encode(out)
	}
}

func command(stdin string, args ...string) (string, error) {
	c := exec.Command(args[0], args[1:]...)
	c.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	c.Stdin = strings.NewReader(stdin)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // finish even if the helper is told to stop
	out, err := c.CombinedOutput()
	return string(out), err
}
