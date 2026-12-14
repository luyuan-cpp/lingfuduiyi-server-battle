package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBattleServerRateLimitAndWSConnCap(t *testing.T) {
	srv := New(Config{
		SharedSecret:    "test-secret-0123456789abcdef0123",
		RateLimitRPS:    0.1,
		RateLimitBurst:  2,
		MaxWSConnsPerIP: 1,
	})
	defer srv.Close()

	h := srv.Handler()
	// First 2 requests consume burst; 3rd must return 429 rate_limited.
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/internal/rooms", strings.NewReader(`{}`))
		req.RemoteAddr = "203.0.113.10:50000"
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if i < 2 && rr.Code == http.StatusTooManyRequests {
			t.Fatalf("request %d should not be rate limited yet", i)
		}
		if i == 2 && rr.Code != http.StatusTooManyRequests {
			t.Fatalf("request 3 expected 429, got %d", rr.Code)
		}
	}

	// Verify per-IP WS connection cap acquire/release lifecycle.
	if !srv.acquireWSConn("203.0.113.20") {
		t.Fatalf("first WS acquire should succeed")
	}
	if srv.acquireWSConn("203.0.113.20") {
		t.Fatalf("second concurrent WS acquire beyond MaxWSConnsPerIP=1 should fail")
	}
	srv.releaseWSConn("203.0.113.20")
	if !srv.acquireWSConn("203.0.113.20") {
		t.Fatalf("WS acquire after release should succeed")
	}
}
