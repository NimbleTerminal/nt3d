// Copyright (c) 2026 Neomantra Corp.

// Command nt3d-serve serves a built browser example and records what the
// page reports back, for running an example on a device nobody can attach a
// debugger to. A phone gives a page WebGPU only over HTTPS, so pass a
// certificate and key the device trusts:
//
//	nt3d-serve -dir dist/canvas -addr :8443 -cert cert.pem -key key.pem
//
// Files are served uncached, .wasm as application/wasm and .webmanifest as
// application/manifest+json. A page sends
// what it observed as JSON in a POST to /report, and each report is appended
// to the -report file as one line: when it arrived, the address and browser
// that sent it, and the report itself. By default it listens on
// 127.0.0.1:8443, and without -cert and -key it serves plain HTTP, which is
// enough for a browser on this machine; pass -addr :8443 to reach it from
// another device on the network.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// maxReportBytes is the largest report recorded.
const maxReportBytes = 1 << 20

// defaultAddr binds loopback only unless -addr overrides it.
const defaultAddr = "127.0.0.1:8443"

// reportLine is one line of the report file.
type reportLine struct {
	Received  string          `json:"received"`
	Remote    string          `json:"remote"`
	UserAgent string          `json:"userAgent"`
	Report    json.RawMessage `json:"report"`
}

// newHandler serves dir and appends each report posted to /report to
// reports as one line of JSON.
func newHandler(dir string, reports io.Writer, now func() time.Time) http.Handler {
	files := http.FileServer(http.Dir(dir))
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/report" {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "POST a report", http.StatusMethodNotAllowed)
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportBytes))
			if err != nil {
				if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
					http.Error(w, "report too large", http.StatusRequestEntityTooLarge)
				} else {
					http.Error(w, "unreadable report", http.StatusBadRequest)
				}
				return
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, body); err != nil {
				http.Error(w, "a report is one JSON value", http.StatusBadRequest)
				return
			}
			line, err := json.Marshal(reportLine{
				Received:  now().UTC().Format(time.RFC3339),
				Remote:    r.RemoteAddr,
				UserAgent: r.UserAgent(),
				Report:    compact.Bytes(),
			})
			if err != nil {
				http.Error(w, "unrecordable report", http.StatusBadRequest)
				return
			}
			mu.Lock()
			_, err = reports.Write(append(line, '\n'))
			mu.Unlock()
			if err != nil {
				log.Printf("report not recorded: %v", err)
				http.Error(w, "report not recorded", http.StatusInternalServerError)
				return
			}
			log.Printf("report from %s (%d bytes)", r.RemoteAddr, len(body))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "GET a file", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case strings.HasSuffix(r.URL.Path, ".wasm"):
			w.Header().Set("Content-Type", "application/wasm")
		case strings.HasSuffix(r.URL.Path, ".webmanifest"):
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		files.ServeHTTP(w, r)
	})
}

// addresses lists the URLs the server answers at on this machine's networks.
func addresses(scheme, addr string) []string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		return []string{fmt.Sprintf("%s://%s/", scheme, net.JoinHostPort(host, port))}
	}
	urls := []string{fmt.Sprintf("%s://localhost:%s/", scheme, port)}
	ifaces, _ := net.InterfaceAddrs()
	for _, a := range ifaces {
		if ip, ok := a.(*net.IPNet); ok && !ip.IP.IsLoopback() && ip.IP.To4() != nil {
			urls = append(urls, fmt.Sprintf("%s://%s:%s/", scheme, ip.IP, port))
		}
	}
	return urls
}

func main() {
	dir := flag.String("dir", ".", "directory to serve")
	addr := flag.String("addr", defaultAddr, "address to listen on (use :8443 for other devices on the network)")
	cert := flag.String("cert", "", "TLS certificate file (PEM); with -key, serves HTTPS")
	key := flag.String("key", "", "TLS private key file (PEM)")
	report := flag.String("report", "reports.jsonl", "file that reports posted to /report are appended to")
	flag.Parse()
	if (*cert == "") != (*key == "") {
		log.Fatal("nt3d-serve: give both -cert and -key, or neither")
	}
	if info, err := os.Stat(*dir); err != nil || !info.IsDir() {
		log.Fatalf("nt3d-serve: %s is not a directory", *dir)
	}
	out, err := os.OpenFile(*report, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		log.Fatalf("nt3d-serve: %v", err)
	}
	defer out.Close()

	scheme := "https"
	if *cert == "" {
		scheme = "http"
		log.Print("serving plain HTTP: a phone needs -cert and -key before it offers WebGPU")
	}
	log.Printf("serving %s, reports to %s", *dir, *report)
	for _, u := range addresses(scheme, *addr) {
		log.Print("  ", u)
	}
	srv := &http.Server{Addr: *addr, Handler: newHandler(*dir, out, time.Now), ReadHeaderTimeout: 10 * time.Second}
	if *cert == "" {
		err = srv.ListenAndServe()
	} else {
		err = srv.ListenAndServeTLS(*cert, *key)
	}
	log.Fatalf("nt3d-serve: %v", err)
}
