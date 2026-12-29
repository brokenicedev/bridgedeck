package main

import (
	"strings"
	"testing"

	"bridgedeck/gateway/internal/gateway"
)

func TestHostsFile(t *testing.T) {
	hosts, _ := gateway.ParseHosts("10.0.0.5 gestionale.cliente.it intranet\n10.0.0.6 mio")
	for _, own := range []string{"", "# Microsoft\r\n127.0.0.1 localhost\r\n1.2.3.4 MIO # my line", "a\n\n", "\ufeff# x\r\n1.2.3.4 mio\r\n"} {
		with := withBlock([]byte(own), hosts)
		if !strings.Contains(string(with), "\r\n10.0.0.5 intranet\r\n") {
			t.Errorf("names missing: %q", with)
		}
		if strings.Contains(strings.ToLower(own), "mio") == strings.Contains(string(with), "10.0.0.6 mio") {
			t.Errorf("the person's line must win: %q", with)
		}
		if again := withBlock(with, hosts); string(again) != string(with) {
			t.Errorf("not stable: %q", again)
		}
		if back := withBlock(with, nil); string(back) != own {
			t.Errorf("not restored: %q, want %q", back, own)
		}
	}
	damaged := blockStart + "\r\n1.2.3.4 x\r\n"
	if got := withoutBlock([]byte(damaged)); string(got) != damaged {
		t.Errorf("guessed: %q", got)
	}
}
