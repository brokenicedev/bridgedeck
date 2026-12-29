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

// openFirewall lets Macs on the local network reach this program. Windows asks
// for permission once; the rule covers only this program, port and local network.
func openFirewall(port int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if firewallOpen(exe) {
		return nil
	}
	log.Print("Windows sta per chiedere il permesso di farsi raggiungere dai Mac: rispondi Sì (serve solo la prima volta).")
	args := fmt.Sprintf(`advfirewall firewall add rule name="%s" dir=in action=allow program="%s" protocol=TCP localport=%d remoteip=localsubnet profile=any`, ruleName, exe, port)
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
		if firewallOpen(exe) {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("non riesco a verificare la regola del firewall di Windows")
}

func firewallOpen(exe string) bool {
	cmd := exec.Command(os.Getenv("SystemRoot")+`\System32\netsh.exe`, "advfirewall", "firewall", "show", "rule", "name="+ruleName, "verbose")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	return err == nil && strings.Contains(strings.ToLower(string(out)), strings.ToLower(exe))
}
