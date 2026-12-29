package client

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"
)

// ServeSOCKS answers SOCKS5 CONNECT requests. Listen on loopback only: it has no password.
func (c *Client) ServeSOCKS(l net.Listener) error {
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		go c.socks(conn)
	}
}

func (c *Client) socks(in net.Conn) {
	defer in.Close()
	in.SetDeadline(time.Now().Add(10 * time.Second))
	host, port, err := socksRequest(in)
	if err != nil {
		return
	}
	in.SetDeadline(time.Time{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	out, err := c.Dial(ctx, host, port)
	cancel()
	if err != nil {
		in.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0}) // host unreachable
		return
	}
	defer out.Close()
	in.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	done := make(chan struct{})
	go func() { defer close(done); pipe(out, in) }()
	pipe(in, out)
	<-done
}

func pipe(dst, src net.Conn) {
	_, err := io.Copy(dst, src)
	if cw, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
		cw.CloseWrite()
		return
	}
	dst.Close()
	src.Close()
}

func socksRequest(c net.Conn) (string, uint16, error) {
	b := make([]byte, 256)
	read := func(n int) error { _, err := io.ReadFull(c, b[:n]); return err }
	if err := read(2); err != nil || b[0] != 5 {
		return "", 0, errors.New("not SOCKS5")
	}
	if err := read(int(b[1])); err != nil {
		return "", 0, err
	}
	c.Write([]byte{5, 0})
	if err := read(4); err != nil {
		return "", 0, err
	}
	if b[1] != 1 {
		c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
		return "", 0, errors.New("only CONNECT is supported")
	}
	var host string
	switch b[3] {
	case 1, 4:
		n := 4
		if b[3] == 4 {
			n = 16
		}
		if err := read(n); err != nil {
			return "", 0, err
		}
		ip, _ := netip.AddrFromSlice(b[:n])
		host = ip.Unmap().String()
	case 3:
		if err := read(1); err != nil {
			return "", 0, err
		}
		n := int(b[0])
		if err := read(n); err != nil {
			return "", 0, err
		}
		host = string(b[:n])
	default:
		return "", 0, errors.New("unknown address type")
	}
	if err := read(2); err != nil {
		return "", 0, err
	}
	return host, binary.BigEndian.Uint16(b), nil
}
