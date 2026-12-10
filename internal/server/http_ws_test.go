package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/sim"
	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/ws"
)

func signedRoomReq(baseURL, secret string, rawBody []byte) *http.Request {
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/internal/rooms", bytes.NewReader(rawBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-LF-Signature", signBytes(secret, rawBody))
	return req
}

func TestWSAuthReconnectAndSignedSettlementCallback(t *testing.T) {
	secret := "battle-test-secret-0123456789abcd"
	var settled atomic.Int32
	cbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		if !verifySig(secret, buf.Bytes(), r.Header.Get("X-LF-Signature")) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		settled.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer cbSrv.Close()

	bSrv := New(Config{SharedSecret: secret})
	defer bSrv.Close()
	ts := httptest.NewServer(bSrv.Handler())
	defer ts.Close()

	reqBody, _ := json.Marshal(protocol.CreateRoomRequest{
		RoomID:            "rm_ws_01",
		RoomCode:          "654321",
		Mode:              "coop_raid",
		BoardID:           "board-01",
		BossID:            "enemy-01",
		SharedBoardTheme:  "board_theme_spring_wealth",
		SettleCallbackURL: cbSrv.URL,
		Players: []protocol.CreateRoomPlayer{
			{PlayerID: "p1", Nickname: "沈青岚", HeroID: "hero-01", Faction: "f01", DeckCardIDs: sim.StarterDecks["f01"], BattleToken: "bt_1"},
			{PlayerID: "p2", Nickname: "苏小铃", HeroID: "hero-02", Faction: "f02", DeckCardIDs: sim.StarterDecks["f02"], BattleToken: "bt_2"},
		},
	})

	// 1. Unsigned room creation MUST be rejected (401)
	respBad, err := http.Post(ts.URL+"/internal/rooms", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("unsigned create: %v", err)
	}
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unsigned room creation, got %d", respBad.StatusCode)
	}

	// 2. Signed room creation succeeds
	hreq := signedRoomReq(ts.URL, secret, reqBody)
	respOK, err := http.DefaultClient.Do(hreq)
	if err != nil || respOK.StatusCode != http.StatusOK {
		t.Fatalf("signed room creation failed: err=%v status=%v", err, respOK)
	}
	_ = respOK.Body.Close()

	// 2b. Duplicate or empty room_id MUST be rejected cleanly
	respDup, err := http.DefaultClient.Do(signedRoomReq(ts.URL, secret, reqBody))
	if err != nil {
		t.Fatalf("duplicate create request failed: %v", err)
	}
	_ = respDup.Body.Close()
	if respDup.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate room_id, got %d", respDup.StatusCode)
	}
	emptyReq, _ := json.Marshal(protocol.CreateRoomRequest{RoomID: "   ", Mode: "duel_pvp", Players: []protocol.CreateRoomPlayer{{PlayerID: "p1", Nickname: "A", HeroID: "hero-01", Faction: "f01", DeckCardIDs: sim.StarterDecks["f01"], BattleToken: "t1"}}})
	respEmpty, err := http.DefaultClient.Do(signedRoomReq(ts.URL, secret, emptyReq))
	if err != nil {
		t.Fatalf("empty room_id create request failed: %v", err)
	}
	_ = respEmpty.Body.Close()
	if respEmpty.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 BadRequest on empty room_id, got %d", respEmpty.StatusCode)
	}

	// 3. Connect both players via WS, test rapid reconnect on p1 (race safety), send firework, concede -> signed settle callback!
	wsBase := strings.Replace(ts.URL, "http://", "ws://", 1)
	c1, err := ws.Dial(wsBase + "/ws/battle?room_id=rm_ws_01&player_id=p1&token=bt_1")
	if err != nil {
		t.Fatalf("dial p1: %v", err)
	}
	c2, err := ws.Dial(wsBase + "/ws/battle?room_id=rm_ws_01&player_id=p2&token=bt_2")
	if err != nil {
		t.Fatalf("dial p2: %v", err)
	}
	defer c2.Close()

	// Read initial snapshot on c1
	_, rawSnap, err := c1.ReadMessage()
	if err != nil {
		t.Fatalf("read snap c1: %v", err)
	}
	var snap protocol.BattleSnapshot
	_ = json.Unmarshal(rawSnap, &snap)
	if snap.SharedBoardTheme != "board_theme_spring_wealth" || snap.PlayerCount != 2 {
		t.Fatalf("unexpected initial WS snapshot: %+v", snap)
	}

	// Reconnect p1 while old connection still open (verifies trySend/closeOnce race safety)
	c1New, err := ws.Dial(wsBase + "/ws/battle?room_id=rm_ws_01&player_id=p1&token=bt_1")
	if err != nil {
		t.Fatalf("reconnect p1: %v", err)
	}
	defer c1New.Close()
	_ = c1.Close()

	// Drain initial snapshot on reconnected socket, send firework & both concede to trigger settlement
	_, _, _ = c1New.ReadMessage()
	_ = c1New.WriteText([]byte(`{"type":"send_firework"}`))
	_ = c1New.WriteText([]byte(`{"type":"concede"}`))
	_ = c2.WriteText([]byte(`{"type":"concede"}`))

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if settled.Load() > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if settled.Load() != 1 {
		t.Fatalf("expected exactly 1 signed settlement callback, got %d", settled.Load())
	}
}

type stubAdvisor struct {
	calledCh chan sim.AdviceRequest
	banter   string
}

func (a *stubAdvisor) Advise(_ context.Context, req sim.AdviceRequest) (sim.TacticalAdvice, error) {
	select {
	case a.calledCh <- req:
	default:
	}
	return sim.TacticalAdvice{
		Epoch:      req.Epoch,
		TurnNumber: req.TurnNumber,
		Bias:       "aggressive",
		Banter:     a.banter,
		Source:     "llm",
	}, nil
}

func TestWSAsyncLLMPrefetchNonBlocking(t *testing.T) {
	secret := "battle-test-secret-0123456789abcd"
	adv := &stubAdvisor{
		calledCh: make(chan sim.AdviceRequest, 4),
		banter:   "太虚洞微，看我破你阵脚！",
	}
	bSrv := New(Config{SharedSecret: secret, LLMAdvisor: adv})
	defer bSrv.Close()
	ts := httptest.NewServer(bSrv.Handler())
	defer ts.Close()

	reqBody, _ := json.Marshal(protocol.CreateRoomRequest{
		RoomID:  "rm_ws_llm",
		Mode:    "coop_raid",
		BoardID: "board-06",
		BossID:  "enemy-06",
		Players: []protocol.CreateRoomPlayer{
			{PlayerID: "p1", Nickname: "沈青岚", HeroID: "hero-01", Faction: "f01", DeckCardIDs: sim.StarterDecks["f01"], BattleToken: "bt_llm_1"},
		},
	})
	hreq := signedRoomReq(ts.URL, secret, reqBody)
	resp, err := http.DefaultClient.Do(hreq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("create room failed: err=%v resp=%v", err, resp)
	}
	_ = resp.Body.Close()

	wsBase := strings.Replace(ts.URL, "http://", "ws://", 1)
	c1, err := ws.Dial(wsBase + "/ws/battle?room_id=rm_ws_llm&player_id=p1&token=bt_llm_1")
	if err != nil {
		t.Fatalf("dial p1: %v", err)
	}
	defer c1.Close()

	// Initial mulligan snapshot
	_, _, _ = c1.ReadMessage()
	// Complete mulligan -> triggers async Slow-Brain prefetch for Turn 1 epoch!
	_ = c1.WriteText([]byte(`{"type":"mulligan","replace_indices":[]}`))
	_, _, _ = c1.ReadMessage()

	select {
	case r := <-adv.calledCh:
		if r.Epoch != 1 || r.Role != "boss" {
			t.Fatalf("unexpected prefetch request: %+v", r)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("expected async LLM prefetch to run after entering battle")
	}

	// Wait briefly for goroutine SubmitTacticalAdvice, then end turn -> Turn 2 boss intent reflects LLM banter!
	time.Sleep(40 * time.Millisecond)
	_ = c1.WriteText([]byte(`{"type":"end_turn"}`))
	_, rawSnap2, err := c1.ReadMessage()
	if err != nil {
		t.Fatalf("read turn 2 snap: %v", err)
	}
	var snap2 protocol.BattleSnapshot
	_ = json.Unmarshal(rawSnap2, &snap2)
	if !strings.Contains(snap2.Boss.Intent, adv.banter) {
		t.Fatalf("expected Turn 2 boss intent to apply prefetched LLM banter, got: %s", snap2.Boss.Intent)
	}
}
