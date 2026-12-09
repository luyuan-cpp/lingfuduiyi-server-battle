package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/server"
	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/sim"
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

	var llmAdvisor sim.LLMAdvisor
	if llmEndpoint := strings.TrimSpace(os.Getenv("LF_LLM_ENDPOINT")); llmEndpoint != "" {
		timeoutMs, _ := strconv.Atoi(envOr("LF_LLM_TIMEOUT_MS", "900"))
		llmModel := envOr("LF_LLM_MODEL", "qwen2.5:3b")
		llmAdvisor = sim.NewOpenAICompatAdvisor(sim.OpenAICompatConfig{
			Endpoint: llmEndpoint,
			Model:    llmModel,
			APIKey:   strings.TrimSpace(os.Getenv("LF_LLM_API_KEY")),
			Timeout:  time.Duration(timeoutMs) * time.Millisecond,
		})
		log.Printf("lf-battle async slow-brain LLM advisor enabled (model=%s, timeout=%dms, fallback=fast-brain)", llmModel, timeoutMs)
	}

	bSrv := server.New(server.Config{SharedSecret: secret, LLMAdvisor: llmAdvisor})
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
