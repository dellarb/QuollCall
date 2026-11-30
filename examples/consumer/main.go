// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/dellarb/quollcall/sdk"
)

func main() {
	endpoint := flag.String("server", quollcall.DefaultURL, "collector origin")
	product := flag.String("product", "example", "product slug created in the dashboard")
	dir := flag.String("data", "./data", "application data directory")
	enabled := flag.Bool("opt-in", false, "enable automatic telemetry for this run")
	local := flag.Bool("local-http", false, "allow loopback HTTP for development")
	duration := flag.Duration("for", 2*time.Second, "time to run automatic reporting")
	proof := flag.Int("proof", -1, "optional local proof difficulty")
	feedback := flag.String("feedback", "", "explicit feedback text to submit after disabling automatic reporting")
	flag.Parse()
	cfg := quollcall.Config{ServerURL: *endpoint, Product: *product, Version: "1.0.0", DataDir: *dir, AllowLocalHTTP: *local, Deployment: "example"}
	if *proof >= 0 {
		cfg.Difficulty = proof
	}
	client, err := quollcall.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	client.SetMetricsProvider(func() map[string]any { return map[string]any{"requests_total": 17, "fallback_enabled": true} })
	client.SetErrorsProvider(func() map[string]uint64 { return map[string]uint64{"provider_timeout": 1} })
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *enabled {
		client.SetConsent(1, 1)
	}
	client.Start()
	if *enabled {
		timer := time.NewTimer(*duration)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	client.SetConsent(0, 0)
	client.Stop()
	if *feedback != "" && ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		if err := client.SendFeedback(ctx, quollcall.Feedback{Type: "general", Subject: "Consumer example", Message: *feedback}); err != nil {
			log.Fatal(err)
		}
	}
}
