package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xjtu-venue-genius/internal/engine"
)

func TestMockBackend_ScenariosAndSlider(t *testing.T) {
	handler := buildMockRouter(t.TempDir())
	ts := httptest.NewServer(handler)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("health failed: %v", err)
	}
	var h map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&h)
	resp.Body.Close()
	if h["mock"] != true {
		t.Fatalf("expected mock=true, got %+v", h)
	}

	lResp, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"account":"2213000001","password":"any"}`))
	if err != nil || lResp.StatusCode != 200 {
		t.Fatalf("login failed: resp=%v err=%v", lResp, err)
	}
	lResp.Body.Close()

	scResp, _ := http.Post(ts.URL+"/api/mock/scenario", "application/json", strings.NewReader(`{"scenario":"zero_dims"}`))
	scResp.Body.Close()

	prepBody := `{"venueId":101,"venueName":"思源羽毛球馆","date":"2026-12-05","slots":[{"areaDetailId":1001,"stockId":5001,"areaName":"1号场","timeSlot":"18:00-19:00","price":20,"date":"2026-12-05","surplus":1}]}`
	pResp, err := http.Post(ts.URL+"/api/booking/prepare", "application/json", strings.NewReader(prepBody))
	if err != nil || pResp.StatusCode != 200 {
		t.Fatalf("prepare failed: resp=%v err=%v", pResp, err)
	}
	var pb engine.PendingBooking
	_ = json.NewDecoder(pResp.Body).Decode(&pb)
	pResp.Body.Close()
	if pb.Captcha.BgWidth != 0 || !strings.HasPrefix(pb.Captcha.BackgroundImage, "data:image/jpeg;base64,") {
		t.Fatalf("expected zero_dims valid jpeg data URI, got width=%d", pb.Captcha.BgWidth)
	}

	cResp, _ := http.Post(ts.URL+"/api/booking/"+pb.PendingID+"/cancel", "application/json", bytes.NewBufferString(`{"tryBackup":false}`))
	cResp.Body.Close()

	sResp, _ := http.Post(ts.URL+"/api/mock/scenario", "application/json", strings.NewReader(`{"scenario":"sprint_countdown","releaseInSeconds":1}`))
	sResp.Body.Close()

	sl1, _ := http.Get(ts.URL + "/api/venues/101/slots?date=2026-12-05")
	var noticeMap map[string]any
	_ = json.NewDecoder(sl1.Body).Decode(&noticeMap)
	sl1.Body.Close()
	if noticeMap["notice"] == nil {
		t.Fatalf("expected notice before sprint release, got %+v", noticeMap)
	}

	time.Sleep(1150 * time.Millisecond)
	sl2, _ := http.Get(ts.URL + "/api/venues/101/slots?date=2026-12-05")
	var slots []map[string]any
	_ = json.NewDecoder(sl2.Body).Decode(&slots)
	sl2.Body.Close()
	if len(slots) == 0 {
		t.Fatalf("expected slots released after countdown")
	}
}
