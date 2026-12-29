package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"bridgedeck/gateway/internal/gateway"
)

// installedVPNs finds the VPN programs in the Start menu, by client ID. The value
// is what to open: the same entry the person would click.
func installedVPNs() map[string]string {
	out, best := map[string]string{}, map[string]int{}
	for _, menu := range []string{os.Getenv("ProgramData"), os.Getenv("AppData")} {
		if menu == "" {
			continue
		}
		filepath.WalkDir(filepath.Join(menu, `Microsoft\Windows\Start Menu\Programs`), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".lnk") {
				return nil // unreadable folders are skipped
			}
			name := d.Name()[:len(d.Name())-len(".lnk")]
			if id, rank, ok := gateway.ClientOfShortcut(name); ok && (out[id] == "" || rank < best[id]) {
				out[id], best[id] = path, rank
			}
			return nil
		})
		// Connections made in the Windows settings.
		if b, err := os.ReadFile(filepath.Join(menu, `Microsoft\Network\Connections\Pbk\rasphone.pbk`)); err == nil && bytes.Contains(b, []byte("[")) {
			out[gateway.WindowsVPN] = "ms-settings:network-vpn"
		}
	}
	return out
}

func openVPN(target string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
