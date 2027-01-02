// Command mockapi serves the deterministic test upstream of pkg/mockapi over
// https (TST-FR-05). docker-compose.yaml and scripts/local-grafana.sh start it
// for the end-to-end tests:
//
//	go run ./tests/mockapi -addr 127.0.0.1:8443
//	go run ./tests/mockapi -probe 127.0.0.1:8443   # exit 0 once it accepts connections
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/yesoreyeram/grafana-entire-app/pkg/mockapi"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8443", "address to listen on")
	hosts := flag.String("hosts", "localhost,127.0.0.1,mockapi", "comma-separated names and IPs of the certificate")
	probe := flag.String("probe", "", "check that a mock API listens on this address, then exit")
	flag.Parse()

	if *probe != "" {
		if err := mockapi.Probe(context.Background(), *probe, 2*time.Second); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := serve(*addr, strings.Split(*hosts, ",")); err != nil {
		log.Fatal(err)
	}
}

// serve runs until SIGINT or SIGTERM, then drains open requests.
func serve(addr string, hosts []string) error {
	tlsConfig, err := mockapi.SelfSignedTLS(hosts, time.Now())
	if err != nil {
		return err
	}
	srv := mockapi.NewServer(addr, tlsConfig, mockapi.NewHandler(mockapi.NewData()))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errs := make(chan error, 1)
	go func() { errs <- srv.ListenAndServeTLS("", "") }()
	log.Printf("mock API on https://%s", addr)

	select {
	case err := <-errs:
		return fmt.Errorf("mock API stopped: %w", err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("stopping the mock API: %w", err)
	}
	return nil
}
