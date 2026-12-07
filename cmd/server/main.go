package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"mediahub/internal/api"
	"mediahub/internal/config"
	"mediahub/internal/database"
	"mediahub/internal/storage"
	"mediahub/web"
)

func main() {
	cfg := config.Load()
	if err := run(cfg, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func run(cfg config.Config, args []string) error {
	cmd := "serve"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		rest = args[1:]
	}
	switch cmd {
	case "serve":
		port, opts, err := parseServeFlags(rest)
		if err != nil {
			return err
		}
		if port != "" {
			addr, err := listenAddr(port)
			if err != nil {
				return err
			}
			cfg.Addr = addr
		}
		if err := serve(cfg, opts); errors.Is(err, errDaemonParent) {
			return nil
		}
		return err
	case "provision", "install":
		return config.Provision(cfg, os.Stdin, os.Stdout, term.IsTerminal(int(os.Stdin.Fd())))
	case "reset-password":
		return config.ResetPassword(cfg, os.Stdin, os.Stdout, term.IsTerminal(int(os.Stdin.Fd())))
	case "rotate-key":
		return config.RotateKey(cfg, os.Stdin, os.Stdout)
	default:
		return fmt.Errorf("comando desconhecido: %s", cmd)
	}
}

func serve(cfg config.Config, opts serveOptions) error {
	if opts.daemon {
		return startDaemon(opts.childArgs)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return err
	}
	db, err := database.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	ok, err := db.Provisioned(context.Background())
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("mediahub ainda não foi provisionado. execute ./install")
	}
	store, err := storage.New(db, cfg.DataDir, cfg.UploadMax)
	if err != nil {
		return err
	}
	app, err := api.New(cfg, db, store, web.Files)
	if err != nil {
		return err
	}
	_ = mime.AddExtensionType(".webp", "image/webp")
	_ = mime.AddExtensionType(".svg", "image/svg+xml")
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	log.Printf("escutando em %s", cfg.Addr)
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
