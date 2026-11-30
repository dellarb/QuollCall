// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/dellarb/quollcall/internal/server"
)

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func run() error {
	if os.Getenv("QUOLLCALL_ADMIN_USER") == "" || os.Getenv("QUOLLCALL_ADMIN_HASH") == "" {
		return errors.New("set QUOLLCALL_ADMIN_USER and QUOLLCALL_ADMIN_HASH")
	}
	capacity, err := strconv.ParseInt(env("QUOLLCALL_CAPACITY_BYTES", "5000000000"), 10, 64)
	if err != nil || capacity < 1048576 {
		return errors.New("QUOLLCALL_CAPACITY_BYTES must be at least 1048576")
	}
	store, err := server.Open(env("QUOLLCALL_DB", "/data/telemetry.db"), capacity)
	if err != nil {
		return err
	}
	defer store.Close()
	ingest, err := server.NewIngest(store, os.Getenv("QUOLLCALL_TRUSTED_PROXIES"))
	if err != nil {
		return err
	}
	public := server.HTTP(env("QUOLLCALL_PUBLIC_ADDR", ":8080"), server.Public(ingest.ServeHTTP))
	private := server.HTTP(env("QUOLLCALL_PRIVATE_ADDR", ":8081"), server.Private(http.NotFoundHandler()))
	return serve(public, private)
}

func serve(public, private *http.Server) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pub, err := net.Listen("tcp", public.Addr)
	if err != nil {
		return err
	}
	defer pub.Close()
	priv, err := net.Listen("tcp", private.Addr)
	if err != nil {
		return err
	}
	defer priv.Close()
	errs := make(chan error, 2)
	go func() { errs <- public.Serve(pub) }()
	go func() { errs <- private.Serve(priv) }()
	select {
	case err = <-errs:
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- public.Shutdown(shutdown) }()
	go func() { done <- private.Shutdown(shutdown) }()
	return errors.Join(err, <-done, <-done)
}

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal(fmt.Errorf("quollcall: %w", err))
	}
}
