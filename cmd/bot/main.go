package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/robertocjunior/zenith-herald/internal/approval"
	"github.com/robertocjunior/zenith-herald/internal/azure"
	"github.com/robertocjunior/zenith-herald/internal/config"
	"github.com/robertocjunior/zenith-herald/internal/logger"
	"github.com/robertocjunior/zenith-herald/internal/store"
	"github.com/robertocjunior/zenith-herald/internal/whatsapp"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "consulta /health local e encerra")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "erro de configuração: %v\n", err)
		os.Exit(1)
	}
	if *healthcheck {
		if err := runHealthcheck(cfg.HealthAddr); err != nil {
			fmt.Fprintf(os.Stderr, "healthcheck falhou: %v\n", err)
			os.Exit(1)
		}
		return
	}

	log := logger.New(cfg.LogLevel, cfg.LogFormat)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, cfg, log)
	stop()
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Error("bot encerrado com erro", "error", err)
		os.Exit(1)
	}
	log.Info("bot encerrado")
}

func run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// A sessão do WhatsApp dá acesso à conta: só o dono do processo pode ler.
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	syscall.Umask(0o077)

	az := azure.New(cfg.AzureOrg, cfg.AzureProject)
	if err := checkPATOwners(ctx, az, cfg.Approvers, log); err != nil {
		return err
	}
	st, err := store.Open(ctx, filepath.Join(cfg.DataDir, "herald.db"))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	wa, err := whatsapp.Open(ctx, filepath.Join(cfg.DataDir, "whatsapp.db"), log)
	if err != nil {
		return err
	}
	defer wa.Close()

	svc := approval.New(cfg, az, wa, st, log)
	wa.OnVote(svc.HandleVote)

	srv := &http.Server{
		Addr:              cfg.HealthAddr,
		Handler:           healthHandler(func() bool { return wa.Ready() && svc.Healthy() }),
		ReadHeaderTimeout: 5 * time.Second,
	}
	failed := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()
	defer func() { _ = srv.Close() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := wa.Connect(ctx, cfg.WhatsAppPhone); err != nil {
			failed <- err
			return
		}
		svc.Run(ctx)
	}()

	select {
	case <-ctx.Done():
	case err = <-failed:
	case err = <-wa.Fatal():
	}
	cancel()
	<-done
	return err
}

// checkPATOwners impede que o voto de uma pessoa seja registrado no nome de outra.
func checkPATOwners(ctx context.Context, az *azure.Client, approvers []config.Approver, log *slog.Logger) error {
	for _, a := range approvers {
		owner, err := az.AuthenticatedEmail(ctx, string(a.PAT))
		if err != nil {
			// Um PAT vencido não derruba o bot para os demais aprovadores.
			log.Warn("não foi possível conferir o dono do PAT", "email", a.Email, "error", err)
			continue
		}
		if owner != a.Email {
			return fmt.Errorf("o PAT cadastrado para %s pertence a %s", a.Email, owner)
		}
	}
	return nil
}

func healthHandler(healthy func() bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		if !healthy() {
			http.Error(w, "indisponível", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

func runHealthcheck(addr string) error {
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Get("http://" + addr + "/health")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}
