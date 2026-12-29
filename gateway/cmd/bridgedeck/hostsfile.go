package main

import (
	"bytes"
	"strings"

	"bridgedeck/gateway/internal/gateway"
)

// The lines BridgeDeck adds to this PC's hosts file, and only those, are between these two.
const (
	blockStart = "# BridgeDeck: inizio (righe automatiche, non modificare)"
	blockEnd   = "# BridgeDeck: fine"
)

// withoutBlock returns the hosts file as the person wrote it.
func withoutBlock(file []byte) []byte {
	for {
		i := bytes.Index(file, []byte(blockStart))
		if i < 0 {
			return file
		}
		n := bytes.Index(file[i:], []byte(blockEnd))
		if n < 0 {
			return file // damaged by hand: do not guess what belongs to whom
		}
		end := i + n + len(blockEnd)
		if bytes.HasPrefix(file[end:], []byte("\r\n")) {
			end += 2
		} else if bytes.HasPrefix(file[end:], []byte("\n")) {
			end++
		}
		file = append(bytes.Clone(file[:i]), file[end:]...)
	}
}

// withBlock returns the hosts file with the names in use. Names the person
// already has in the file are left to them.
func withBlock(file []byte, hosts []gateway.Host) []byte {
	own := withoutBlock(file)
	taken := map[string]bool{}
	for line := range strings.Lines(string(own)) {
		line, _, _ = strings.Cut(line, "#")
		if f := strings.Fields(line); len(f) > 1 {
			for _, n := range f[1:] {
				taken[strings.ToLower(n)] = true
			}
		}
	}
	var b strings.Builder
	for _, h := range hosts {
		if !taken[h.Name] {
			b.WriteString(h.IP.String() + " " + h.Name + "\r\n")
		}
	}
	if b.Len() == 0 {
		return own
	}
	// The block goes first, so that removing it gives back exactly the same file.
	mark := []byte{}
	if rest, ok := bytes.CutPrefix(own, []byte("\ufeff")); ok {
		mark, own = []byte("\ufeff"), rest
	}
	return append(append(mark, blockStart+"\r\n"+b.String()+blockEnd+"\r\n"...), own...)
}
