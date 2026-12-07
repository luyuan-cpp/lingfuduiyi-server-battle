package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/server"
)

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func main() {
	env := strings.ToLower(envOr("LF_ENV", "dev"))
	secret := envOr("LF_SHARED_SECRET", "dev-lingfuduiyi-shared-secret-local-only")
	if env == "production" && (len(secret) < 24 || strings.Contains(strings.ToLower(secret), "dev-")) {
		log.Fatalf("LF_ENV=production refuses weak/default LF_SHARED_SECRET")
	}

	bSrv := server.New(server.Config{SharedSecret: secret})
	addr := envOr("LF_BATTLE_ADDR", ":19400")
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           bSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("lf-battle listening on %s (env=%s, elastic 1..5 players)", addr, env)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("lf-battle listen error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Printf("lf-battle shutting down gracefully...")
	bSrv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}
