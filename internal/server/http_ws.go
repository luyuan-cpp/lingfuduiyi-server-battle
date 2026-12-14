package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/sim"
	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/ws"
)

type Config struct {
	SharedSecret    string
	RoomIdleTTL     time.Duration
	LLMAdvisor      sim.LLMAdvisor // optional async Slow-Brain; nil = pure local Fast Brain
	MaxWSConnsPerIP int            // per-IP concurrent WS limit (default 32)
	RateLimitRPS    float64        // HTTP/WS upgrade token bucket refill rate per IP (default 40)
	RateLimitBurst  float64        // HTTP/WS upgrade burst capacity per IP (default 80)
}

type ipBucket struct {
	tokens   float64
	lastTick time.Time
}

type clientSession struct {
	playerID  string
	conn      *ws.Conn
	sendCh    chan []byte
	closed    bool
	closeMu   sync.Mutex
	closeOnce sync.Once
}

func newClientSession(playerID string, conn *ws.Conn) *clientSession {
	return &clientSession{
		playerID: playerID,
		conn:     conn,
		sendCh:   make(chan []byte, 32),
	}
}

// trySend avoids panic on concurrent reconnect closing the previous session channel.
func (c *clientSession) trySend(msg []byte) {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.sendCh <- msg:
	default:
	}
}

func (c *clientSession) close() {
	c.closeOnce.Do(func() {
		c.closeMu.Lock()
		c.closed = true
		close(c.sendCh)
		c.closeMu.Unlock()
		_ = c.conn.Close()
	})
}

type managedRoom struct {
	engine     *sim.BattleRoom
	mu         sync.Mutex
	sessions   map[string]*clientSession
	lastActive time.Time
	finishedAt time.Time
}

type Server struct {
	cfg           Config
	mu            sync.RWMutex
	rooms         map[string]*managedRoom
	httpClient    *http.Client
	stopCh        chan struct{}
	rateMu        sync.Mutex
	ipBuckets     map[string]*ipBucket
	wsConnsPerIP  map[string]int
}

func New(cfg Config) *Server {
	if cfg.RoomIdleTTL <= 0 {
		cfg.RoomIdleTTL = 15 * time.Minute
	}
	if cfg.MaxWSConnsPerIP <= 0 {
		cfg.MaxWSConnsPerIP = 32
	}
	if cfg.RateLimitRPS <= 0 {
		cfg.RateLimitRPS = 40
	}
	if cfg.RateLimitBurst <= 0 {
		cfg.RateLimitBurst = 80
	}
	s := &Server{
		cfg:          cfg,
		rooms:        map[string]*managedRoom{},
		httpClient:   &http.Client{Timeout: 6 * time.Second},
		stopCh:       make(chan struct{}),
		ipBuckets:    map[string]*ipBucket{},
		wsConnsPerIP: map[string]int{},
	}
	go s.reapLoop()
	return s
}

func clientIP(r *http.Request) string {
	if xf := strings.TrimSpace(r.Header.Get("X-Real-IP")); xf != "" {
		return xf
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (s *Server) allowRate(ip string) bool {
	if ip == "" {
		return true
	}
	now := time.Now()
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	b := s.ipBuckets[ip]
	if b == nil {
		b = &ipBucket{tokens: s.cfg.RateLimitBurst, lastTick: now}
		s.ipBuckets[ip] = b
	}
	elapsed := now.Sub(b.lastTick).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * s.cfg.RateLimitRPS
		if b.tokens > s.cfg.RateLimitBurst {
			b.tokens = s.cfg.RateLimitBurst
		}
		b.lastTick = now
	}
	if b.tokens < 1.0 {
		return false
	}
	b.tokens -= 1.0
	return true
}

func (s *Server) acquireWSConn(ip string) bool {
	if ip == "" {
		return true
	}
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	if s.wsConnsPerIP[ip] >= s.cfg.MaxWSConnsPerIP {
		return false
	}
	s.wsConnsPerIP[ip]++
	return true
}

func (s *Server) releaseWSConn(ip string) {
	if ip == "" {
		return
	}
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	if cur := s.wsConnsPerIP[ip]; cur <= 1 {
		delete(s.wsConnsPerIP, ip)
	} else {
		s.wsConnsPerIP[ip] = cur - 1
	}
}

func (s *Server) Close() {
	select {
	case <-s.stopCh:
	default:
		close(s.stopCh)
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/internal/rooms", s.handleCreateRoom)
	mux.HandleFunc("/ws/battle", s.handleWS)
	return withCORS(s.withRateLimit(mux))
}

func (s *Server) withRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			ip := clientIP(r)
			if !s.allowRate(ip) {
				log.Printf("AUDIT battle_rate_limited ip=%s path=%s", ip, r.URL.Path)
				writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "rate_limited"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-LF-Signature")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func signBytes(secret string, data []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}

func verifySig(secret string, data []byte, sig string) bool {
	if strings.TrimSpace(sig) == "" {
		return false
	}
	return hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(sig))), []byte(signBytes(secret, data)))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	cnt := len(s.rooms)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "service": "lingfuduiyi-lf-battle", "active_rooms": cnt, "min_players": 1, "max_players": 5,
	})
}

func (s *Server) handleCreateRoom(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !verifySig(s.cfg.SharedSecret, raw, r.Header.Get("X-LF-Signature")) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_signature"})
		return
	}
	var req protocol.CreateRoomRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if strings.TrimSpace(req.RoomID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "room_id required"})
		return
	}
	eng, err := sim.NewBattleRoom(req, time.Now().UnixNano())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	mr := &managedRoom{
		engine:     eng,
		sessions:   map[string]*clientSession{},
		lastActive: time.Now(),
	}
	s.mu.Lock()
	if _, exists := s.rooms[req.RoomID]; exists {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "room_id already exists"})
		return
	}
	s.rooms[req.RoomID] = mr
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "room_id": req.RoomID, "mode": eng.Mode, "player_count": len(req.Players), "seed": eng.Seed, "combat_bonus": 0,
	})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	roomID := strings.TrimSpace(q.Get("room_id"))
	playerID := strings.TrimSpace(q.Get("player_id"))
	token := strings.TrimSpace(q.Get("token"))

	s.mu.RLock()
	mr := s.rooms[roomID]
	s.mu.RUnlock()
	if mr == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "room_not_found"})
		return
	}
	if !mr.engine.Authenticate(playerID, token) {
		log.Printf("AUDIT ws_auth_failed ip=%s room=%s player=%s", clientIP(r), roomID, playerID)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_battle_token"})
		return
	}
	ip := clientIP(r)
	if !s.acquireWSConn(ip) {
		log.Printf("AUDIT ws_conn_limit_exceeded ip=%s room=%s max=%d", ip, roomID, s.cfg.MaxWSConnsPerIP)
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "too_many_ws_connections"})
		return
	}
	defer s.releaseWSConn(ip)

	conn, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	sess := newClientSession(playerID, conn)

	mr.mu.Lock()
	if prev := mr.sessions[playerID]; prev != nil {
		prev.close()
	}
	mr.sessions[playerID] = sess
	mr.lastActive = time.Now()
	mr.mu.Unlock()
	mr.engine.SetConnected(playerID, true)

	// Writer goroutine
	go func() {
		for msg := range sess.sendCh {
			_ = sess.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := sess.conn.WriteText(msg); err != nil {
				break
			}
		}
		sess.close()
	}()

	// Send immediate authoritative snapshot on join/reconnect and notify peers
	s.broadcastSnapshots(mr)

	// Reader loop
	for {
		_ = conn.SetReadDeadline(time.Now().Add(120 * time.Second))
		_, payload, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var act protocol.ClientAction
		if err := json.Unmarshal(payload, &act); err != nil {
			errMsg, _ := json.Marshal(map[string]any{"type": "error", "message": "invalid json"})
			sess.trySend(errMsg)
			continue
		}
		if act.Type == "ping" {
			pong, _ := json.Marshal(map[string]any{"type": "pong"})
			sess.trySend(pong)
			continue
		}
		finished, err := mr.engine.ApplyAction(playerID, act)
		mr.mu.Lock()
		mr.lastActive = time.Now()
		if finished && mr.finishedAt.IsZero() {
			mr.finishedAt = time.Now()
		}
		mr.mu.Unlock()
		if err != nil {
			errMsg, _ := json.Marshal(map[string]any{"type": "error", "message": err.Error()})
			sess.trySend(errMsg)
			continue
		}
		s.broadcastSnapshots(mr)
		if finished {
			s.dispatchSettlementAsync(mr)
		} else {
			s.maybePrefetchAIAdviceAsync(mr)
		}
	}

	// Clean disconnect without closing a newer replacement session
	mr.mu.Lock()
	if mr.sessions[playerID] == sess {
		delete(mr.sessions, playerID)
		mr.engine.SetConnected(playerID, false)
	}
	mr.mu.Unlock()
	sess.close()
	s.broadcastSnapshots(mr)
}

func (s *Server) broadcastSnapshots(mr *managedRoom) {
	mr.mu.Lock()
	targets := make([]*clientSession, 0, len(mr.sessions))
	for _, sess := range mr.sessions {
		targets = append(targets, sess)
	}
	mr.mu.Unlock()

	for _, sess := range targets {
		snap := mr.engine.SnapshotFor(sess.playerID)
		raw, err := json.Marshal(snap)
		if err == nil {
			sess.trySend(raw)
		}
	}
}

func (s *Server) maybePrefetchAIAdviceAsync(mr *managedRoom) {
	if s.cfg.LLMAdvisor == nil {
		return
	}
	req, ok := mr.engine.BuildAdviceRequest()
	if !ok {
		return
	}
	advisor := s.cfg.LLMAdvisor
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-s.stopCh:
				cancel()
			case <-ctx.Done():
			}
		}()
		adv, err := advisor.Advise(ctx, req)
		if err != nil {
			return
		}
		mr.engine.SubmitTacticalAdvice(adv)
	}()
}

func (s *Server) dispatchSettlementAsync(mr *managedRoom) {
	payload, ok := mr.engine.MarkSettledIfPending()
	if !ok || strings.TrimSpace(mr.engine.SettleCallback) == "" {
		return
	}
	raw, _ := json.Marshal(payload)
	sig := signBytes(s.cfg.SharedSecret, raw)
	cbURL := mr.engine.SettleCallback

	go func() {
		backoffs := []time.Duration{0, 400 * time.Millisecond, 1200 * time.Millisecond}
		for attempt, delay := range backoffs {
			if delay > 0 {
				time.Sleep(delay)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, cbURL, bytes.NewReader(raw))
			if err != nil {
				cancel()
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-LF-Signature", sig)
			resp, err := s.httpClient.Do(req)
			cancel()
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode < 500 {
					return
				}
				log.Printf("settle callback attempt %d returned %d for room %s", attempt+1, resp.StatusCode, payload.RoomID)
			} else {
				log.Printf("settle callback attempt %d failed for room %s: %v", attempt+1, payload.RoomID, err)
			}
		}
	}()
}

func (s *Server) reapLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-ticker.C:
			s.mu.Lock()
			for id, mr := range s.rooms {
				mr.mu.Lock()
				staleFinished := !mr.finishedAt.IsZero() && now.Sub(mr.finishedAt) > 2*time.Minute
				staleIdle := (len(mr.sessions) == 0 && now.Sub(mr.lastActive) > s.cfg.RoomIdleTTL) ||
					now.Sub(mr.lastActive) > 2*s.cfg.RoomIdleTTL
				if staleFinished || staleIdle {
					for _, sess := range mr.sessions {
						sess.close()
					}
					delete(s.rooms, id)
				}
				mr.mu.Unlock()
			}
			s.mu.Unlock()
		}
	}
}
