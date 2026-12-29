//go:build !windows

package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"bridgedeck/gateway/internal/gateway"
)

func openFirewall(int) error { return nil }

func main() {
	log.SetFlags(log.Ltime)
	b, err := startBridge(parseOptions(), func(gateway.PairEvent) {})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Errore:", err)
		os.Exit(1)
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	go func() { <-interrupt; b.stop() }()
	go console(b)
	<-b.done
}

func console(b *bridge) {
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		f := strings.Fields(strings.ToLower(in.Text()))
		if len(f) == 0 {
			continue
		}
		peers := b.gw.Peers()
		switch f[0] {
		case "mac":
			online := b.gw.Connected()
			for i, p := range peers {
				fmt.Printf("  %d. %s, dal %s, collegato: %v\n", i+1, p.Name, p.Added.Local().Format("02/01/2006"), online[p.Key])
			}
		case "revoca":
			n := 0
			if len(f) == 2 {
				n, _ = strconv.Atoi(f[1])
			}
			if n < 1 || n > len(peers) {
				fmt.Println("  Usa: revoca N, con il numero mostrato da \"mac\".")
			} else if err := b.gw.Revoke(peers[n-1].Key); err != nil {
				fmt.Println("  Errore:", err)
			}
		case "stato":
			fmt.Printf("  %+v\n", b.gw.VPN())
		case "esci":
			b.stop()
			return
		default:
			fmt.Println("Comandi: stato, mac, revoca N, esci")
		}
	}
}
