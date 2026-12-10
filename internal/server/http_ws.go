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
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/sim"
	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/ws"
)

type Config struct {
	SharedSecret string
	RoomIdleTTL  time.Duration
	LLMAdvisor   sim.LLMAdvisor // optional async Slow-Brain; nil = pure local Fast Brain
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
	cfg        Config
	mu         sync.RWMutex
	rooms      map[string]*managedRoom
	httpClient *http.Client
	stopCh     chan struct{}
}

func New(cfg Config) *Server {
	if cfg.RoomIdleTTL <= 0 {
		cfg.RoomIdleTTL = 15 * time.Minute
	}
	s := &Server{
		cfg:        cfg,
		rooms:      map[string]*managedRoom{},
		httpClient: &http.Client{Timeout: 6 * time.Second},
		stopCh:     make(chan struct{}),
	}
	go s.reapLoop()
	return s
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
	return withCORS(mux)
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
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid_battle_token"})
		return
	}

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
