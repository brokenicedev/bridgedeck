package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"bridgedeck/gateway/internal/gateway"
)

// The names in use also work on this PC: they are in its hosts file while
// BridgeDeck is on. Only administrators can write there, so a small helper does
// it: Windows asks once, and the helper cleans up when BridgeDeck ends.

const namesCommand = "_nomi"

func hostsPath() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = `C:\Windows\System32`
	}
	return filepath.Join(dir, `drivers\etc\hosts`)
}

func helperMutex(pid int) *uint16 {
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf(`Local\BridgeDeck.Nomi.%d`, pid))
	return name
}

// pcNames keeps this PC's hosts file in step with the lists.
type pcNames struct {
	hosts   func() []gateway.Host
	refused atomic.Bool // the person said no: do not insist
	retry   atomic.Bool
	missing atomic.Bool // names in use that do not work on this PC
}

func (p *pcNames) run() {
	base, err := os.UserCacheDir()
	if err != nil {
		return
	}
	request := filepath.Join(base, "BridgeDeck", "nomi-pc.txt")
	last, wrong := "-", 0
	for ; ; time.Sleep(time.Second) {
		hosts := p.hosts()
		var b strings.Builder
		for _, h := range hosts {
			fmt.Fprintf(&b, "%s %s\n", h.IP, h.Name)
		}
		if text := b.String(); text != last {
			os.MkdirAll(filepath.Dir(request), 0o700)
			if err := os.WriteFile(request+".tmp", []byte(text), 0o600); err != nil {
				continue
			}
			if os.Rename(request+".tmp", request) != nil {
				continue
			}
			last = text
			p.refused.Store(false)
		}
		if p.retry.Swap(false) {
			p.refused.Store(false)
		}
		file, err := os.ReadFile(hostsPath())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		done := bytes.Equal(withBlock(file, hosts), file)
		if done {
			wrong = 0
		} else {
			wrong++
		}
		p.missing.Store(!done && len(hosts) > 0 && (p.refused.Load() || wrong > 15))
		if done && len(hosts) == 0 {
			p.refused.Store(false)
			continue
		}
		if p.refused.Load() || helperRunning() {
			continue
		}
		log.Print("Windows sta per chiedere il permesso di usare i nomi dei server anche su questo PC: rispondi Sì.")
		if err := startHelper(request); err != nil {
			p.refused.Store(true)
			p.missing.Store(!done)
			log.Print("I nomi dei server valgono solo sui Mac: ", err, ".")
		}
	}
}

func helperRunning() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, helperMutex(os.Getpid()))
	if err == nil {
		windows.CloseHandle(h)
		return true
	}
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) // it exists, and belongs to the administrator
}

func startHelper(request string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	args, err := windows.UTF16PtrFromString(fmt.Sprintf("%s %d %s", namesCommand, os.Getpid(), syscall.EscapeArg(request)))
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, file, args, nil, windows.SW_HIDE); err != nil {
		return errors.New("permesso negato")
	}
	for range 40 {
		if helperRunning() {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("il programma che li scrive non è partito")
}

// serveNames is the helper. It runs as administrator until the BridgeDeck that
// started it ends. What it reads is checked again: only names and addresses pass.
func serveNames(args []string) {
	if len(args) != 2 {
		return
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil {
		return
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	mutex, err := windows.CreateMutex(nil, false, helperMutex(pid))
	if err != nil {
		return // already running
	}
	defer windows.CloseHandle(mutex)
	path := hostsPath()
	for {
		event, err := windows.WaitForSingleObject(parent, 500)
		if err != nil || event != uint32(windows.WAIT_TIMEOUT) {
			for range 10 { // another program may be reading the file
				if writeHosts(path, nil) == nil {
					return
				}
				time.Sleep(300 * time.Millisecond)
			}
			return
		}
		text, err := os.ReadFile(args[1])
		if err != nil {
			continue
		}
		if hosts, err := gateway.ParseHosts(string(text)); err == nil {
			writeHosts(path, hosts)
		}
	}
}

func writeHosts(path string, hosts []gateway.Host) error {
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	next := withBlock(old, hosts)
	if bytes.Equal(old, next) {
		return nil
	}
	// Written in place, to keep the file's permissions. The copy is for emergencies.
	if own := withoutBlock(old); len(own) > 0 {
		if err := os.WriteFile(path+".bridgedeck-copia", own, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, next, 0o644); err != nil {
		return err
	}
	flush := exec.Command(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(path))), "ipconfig.exe"), "/flushdns")
	flush.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	flush.Run()
	return nil
}
