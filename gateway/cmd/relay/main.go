// Command relay is the public meeting point for Macs and gateways.
package main

import (
	"crypto/tls"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"bridgedeck/gateway/internal/relay"

	"golang.org/x/crypto/acme/autocert"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "address without TLS, for tests or behind a reverse proxy")
	domain := flag.String("domain", "", "public domain: listens on 443 with a Let's Encrypt certificate")
	certs := flag.String("certs", "certs", "folder for the certificates")
	flag.Parse()
	token := os.Getenv("BRIDGEDECK_RELAY_TOKEN")
	if len(token) < 24 {
		log.Fatal("set BRIDGEDECK_RELAY_TOKEN to at least 24 random characters (openssl rand -hex 32)")
	}

	mux := http.NewServeMux()
	mux.Handle("/relay", relay.New(token, log.Printf))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	if *domain == "" {
		log.Printf("relay on http://%s/relay", *listen)
		log.Fatal(srv.ListenAndServe())
	}
	m := &autocert.Manager{Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(*domain), Cache: autocert.DirCache(*certs)}
	srv.Addr, srv.TLSConfig = ":443", m.TLSConfig()
	// WebSocket needs HTTP/1.1; the ACME challenge protocol must stay.
	srv.TLSConfig.NextProtos = []string{"http/1.1", "acme-tls/1"}
	srv.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){} // disables HTTP/2
	log.Printf("relay on wss://%s/relay", *domain)
	log.Fatal(srv.ListenAndServeTLS("", ""))
}
