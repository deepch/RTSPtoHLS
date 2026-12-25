package server

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRegistrationLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s, err := New(ctx, nil, Options{})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); s.Wait() }()
	register := func(i int) (int, string) {
		w := httptest.NewRecorder()
		s.byURL(w, httptest.NewRequest("GET", fmt.Sprintf("/stream/url?url=rtsp://cam/%d", i), nil))
		return w.Code, w.Body.String()
	}
	_, first := register(0)
	for i := 1; i < 4096; i++ {
		register(i)
	}
	if code, body := register(0); code != 200 || body != first {
		t.Fatal("existing URL changed")
	}
	if code, _ := register(5000); code != 503 {
		t.Fatalf("registry kept growing: %d", code)
	}
}

func TestFailedSessionExpires(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s, err := New(ctx, nil, Options{})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); s.Wait() }()
	ss := s.sessions
	ss.mu.Lock()
	ss.byID["failed"] = &session{err: context.DeadlineExceeded, failedAt: time.Now().Add(-2 * failCache)}
	ss.mu.Unlock()
	deadline := time.Now().Add(2 * failCache)
	for time.Now().Before(deadline) {
		ss.mu.Lock()
		_, exists := ss.byID["failed"]
		ss.mu.Unlock()
		if !exists {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("expired error retained")
}

func TestActiveLinkSurvivesExpiry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s, err := New(ctx, nil, Options{})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); s.Wait() }()
	s.register("active", "rtsp://one")
	s.register("idle", "rtsp://two")
	s.sessions.mu.Lock()
	s.sessions.byID["active"] = &session{running: true}
	s.sessions.mu.Unlock()
	s.expire(time.Now().Add(urlIdle))
	if _, ok := s.resolve("idle"); ok {
		t.Fatal("idle URL retained")
	}
	if u, ok := s.resolve("active"); !ok || u != "rtsp://one" {
		t.Fatal("lost active URL")
	}
}
