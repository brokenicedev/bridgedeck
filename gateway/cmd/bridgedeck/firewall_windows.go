package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const ruleName = "BridgeDeck"

// Private networks: the office, and VPNs into it. The Internet stays out.
const allowedFrom = "localsubnet,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10"

// openFirewall lets Macs in the office, or connected to it by VPN, reach this program. Windows asks
// for permission once; the rule covers only this program, port and private networks.
func openFirewall(port int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exists, open := firewallRule(exe)
	if open {
		return nil
	}
	log.Print("Windows sta per chiedere il permesso di farsi raggiungere dai Mac: rispondi Sì (serve solo la prima volta).")
	args := fmt.Sprintf(`advfirewall firewall add rule name="%s" dir=in action=allow program="%s" protocol=TCP localport=%d remoteip=%s profile=any`, ruleName, exe, port, allowedFrom)
	if exists { // made by a version that accepted only the local network
		args = fmt.Sprintf(`advfirewall firewall set rule name="%s" new remoteip=%s`, ruleName, allowedFrom)
	}
	netsh, _ := windows.UTF16PtrFromString(os.Getenv("SystemRoot") + `\System32\netsh.exe`)
	verb, _ := windows.UTF16PtrFromString("runas")
	params, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, netsh, params, nil, windows.SW_HIDE); err != nil {
		return errors.New("permesso negato: i Mac potrebbero non riuscire a collegarsi. Premi Consenti e rispondi Sì")
	}
	for range 20 {
		if _, open := firewallRule(exe); open {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("non riesco a verificare la regola del firewall di Windows")
}

// firewallRule reports whether there is a rule for exe, and whether it accepts VPNs too.
func firewallRule(exe string) (exists, open bool) {
	cmd := exec.Command(os.Getenv("SystemRoot")+`\System32\netsh.exe`, "advfirewall", "firewall", "show", "rule", "name="+ruleName, "verbose")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	exists = err == nil && strings.Contains(strings.ToLower(string(out)), strings.ToLower(exe))
	return exists, exists && strings.Contains(string(out), "100.64.0.0")
}
