package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"kavita/internal/catalog"
	"kavita/internal/server"
)

func env(name, fallback string) string {
	if v := os.Getenv("KAVITA_" + name); v != "" {
		return v
	}
	return fallback
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	user, err := strconv.Atoi(env("USER_ID", "1"))
	if err != nil {
		log.Fatal(err)
	}
	cfg := server.Config{
		Web:             env("WEB", "web/dist"),
		Data:            env("DATA", "data"),
		DeviceKey:       env("DEVICE_KEY", ""),
		DeviceOrigin:    env("DEVICE_ORIGIN", ""),
		ImportReaders:   env("IMPORT_READERS", "") == "true",
		PrimaryProgress: env("PRIMARY_PROGRESS", "") == "true",
		MailConfig:      env("MAIL_CONFIG", ""),
		HardcoverToken:  env("HARDCOVER_TOKEN", ""),
		HardcoverTags:   env("HARDCOVER_TAGS", "") == "legacy",
		Catalog: catalog.Config{
			Books: env("BOOKS", ""), Magazines: env("MAGAZINES", ""), Comics: env("COMICS", ""),
			Legacy: env("LEGACY", ""), UserID: user,
		},
	}
	deviceAddr := env("DEVICE_ADDR", "")
	if (deviceAddr != "" || cfg.DeviceOrigin != "" || cfg.ImportReaders) && cfg.DeviceKey == "" {
		log.Fatal("Device access requires KAVITA_DEVICE_KEY")
	}
	app, err := server.Open(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()
	if len(os.Args) == 2 && os.Args[1] == "--import-kavita" {
		if err := app.ImportKavita(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) != 1 {
		log.Fatal("Run without arguments to serve Quilt or use --import-kavita for a one-time import")
	}
	if cfg.Catalog.Legacy != "" || cfg.MailConfig == "legacy" || cfg.HardcoverTags || cfg.ImportReaders {
		log.Fatal("Use --import-kavita once with the old configuration, then remove the legacy mount and import options to run Quilt")
	}
	monitor := catalog.NewMonitor(ctx, cfg.Catalog)
	if err = app.Scan(ctx); err != nil {
		log.Fatal(err)
	}
	handler, deviceHandler, err := app.Handlers()
	if err != nil {
		log.Fatal(err)
	}
	interval, err := time.ParseDuration(env("SCAN_INTERVAL", "15m"))
	if err != nil {
		log.Fatal(err)
	}
	servers := []*http.Server{{Addr: env("ADDR", "127.0.0.1:45003"), Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}}
	if deviceAddr != "" {
		servers = append(servers, &http.Server{Addr: deviceAddr, Handler: deviceHandler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second})
	}
	var workers sync.WaitGroup
	workers.Go(func() { app.RunMetadataUpdates(ctx) })
	workers.Go(func() { app.RunHardcoverExports(ctx) })
	workers.Go(func() { monitor.Run(ctx, app.Scan) })
	for _, srv := range servers {
		srv.BaseContext = func(net.Listener) context.Context { return ctx }
		listener, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("listening on %s", srv.Addr)
		workers.Go(func() {
			if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
				log.Fatal(err)
			}
		})
	}
	schedule := func(interval time.Duration, task func(context.Context) error) {
		workers.Go(func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					if err := task(ctx); err != nil {
						log.Printf("scheduled task: %v", err)
					}
				case <-ctx.Done():
					return
				}
			}
		})
	}
	if interval > 0 {
		schedule(interval, app.Scan)
	}
	<-ctx.Done()
	timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		workers.Go(func() {
			if err := srv.Shutdown(timeout); err != nil {
				log.Print(err)
			}
		})
	}
	workers.Wait()
}
