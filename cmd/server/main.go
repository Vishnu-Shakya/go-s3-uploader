package main

import (
	"context"
	"errors"
	"flag"
	"github.com/joho/godotenv"
	"log"
	"net/http"
	"next-s3-uploader/internal/app"
	"next-s3-uploader/pkg/storage"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	envFile := flag.String("env", "../.env", "Environment file (existing environment variables take precedence)")
	flag.Parse()
	if err := godotenv.Load(*envFile); err != nil && !os.IsNotExist(err) {
		log.Fatal("Could not parse environment file")
	}
	cfg, err := app.ConfigFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	store, err := storage.New(context.Background(), cfg.Storage)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: cfg.Address, Handler: app.New(cfg, store).Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 1 << 16}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Printf("Go API listening on %s; application origin %s", cfg.Address, cfg.Origin)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
