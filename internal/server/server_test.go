package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/av/relay"
	"github.com/deepch/vdk/format/hls"
)

// source is a fake relay.Source that loops the fixture in real time.
type source struct {
	f       fixture
	packets chan *av.Packet
	signals chan int
	done    chan struct{}
	once    sync.Once
}

func newSource(f fixture) *source {
	s := &source{f: f, packets: make(chan *av.Packet), signals: make(chan int), done: make(chan struct{})}
	go func() {
		var offset time.Duration
		start := time.Now()
		for {
			for _, p := range f.packets {
				p := p
				p.Time += offset
				// fast: 4x real time
				if d := time.Until(start.Add(p.Time / 4)); d > 0 {
					select {
					case <-time.After(d):
					case <-s.done:
						return
					}
				}
				select {
				case s.packets <- &p:
				case <-s.done:
					return
				}
			}
			offset += 12 * 40 * time.Millisecond
		}
	}()
	return s
}
func (s *source) Codecs() []av.CodecData     { return s.f.codecs }
func (s *source) Packets() <-chan *av.Packet { return s.packets }
func (s *source) Signals() <-chan int        { return s.signals }
func (s *source) Close()                     { s.once.Do(func() { close(s.done) }) }

type env struct {
	t     *testing.T
	srv   *httptest.Server
	hub   *relay.Hub
	s     *Server
	dials *int32
}

func newEnv(t *testing.T, opts Options, streams map[string]relay.Config) *env {
	t.Helper()
	f := loadFixture(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	dials := new(int32)
	hub := relay.NewHub(ctx, relay.Options{
		Dial: func(cfg relay.Config) (relay.Source, error) {
			mu.Lock()
			*dials++
			mu.Unlock()
			if strings.Contains(cfg.URL, "offline") {
				return nil, errors.New("dial tcp: connection refused")
			}
			return newSource(f), nil
		},
		RetryDelay:   20 * time.Millisecond,
		CodecTimeout: 300 * time.Millisecond,
		IdleTimeout:  200 * time.Millisecond,
		Logf:         t.Logf,
	})
	for name, c := range streams {
		if err := hub.Add(name, c); err != nil {
			t.Fatal(err)
		}
	}
	if opts.Web == nil {
		opts.Web = os.DirFS("../../web")
	}
	if opts.HLS.SegmentDuration == 0 {
		opts.HLS.SegmentDuration = 200 * time.Millisecond
	}
	s, err := New(ctx, hub, opts)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		s.Wait()
		hub.Wait()
	})
	return &env{t: t, srv: srv, hub: hub, s: s, dials: dials}
}

func (e *env) get(path string) (int, string, http.Header) {
	e.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

var segRe = regexp.MustCompile(`seg/\d+\.m4s`)

// playlist waits until the playlist lists n segments.
func (e *env) playlist(base string, n int) string {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, body, h := e.get(base + "index.m3u8")
		if code == 200 && len(segRe.FindAllString(body, -1)) >= n {
			if ct := h.Get("Content-Type"); ct != "application/vnd.apple.mpegurl" {
				e.t.Errorf("playlist content type %q", ct)
			}
			return body
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("playlist %s: %d\n%s", base, code, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func probe(t *testing.T, media []byte, want ...string) {
	t.Helper()
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	name := filepath.Join(t.TempDir(), "out.mp4")
	os.WriteFile(name, media, 0o644)
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0", name).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe: %v\n%s", err, out)
	}
	for _, w := range want {
		if !strings.Contains(string(out), w) {
			t.Errorf("ffprobe: no %q in\n%s", w, out)
		}
	}
	dec, err := exec.Command("ffmpeg", "-v", "error", "-i", name, "-f", "null", "-").CombinedOutput()
	if err != nil || len(bytes.TrimSpace(dec)) > 0 {
		t.Fatalf("decode: %v\n%s", err, dec)
	}
}

func TestHLS(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{
		"cam":  {URL: "rtsp://cam/1"},
		"lazy": {URL: "rtsp://cam/2", OnDemand: true},
	})
	for _, base := range []string{"/stream/hls/cam/", "/stream/hls/lazy/", "/play/hls/cam/"} {
		pl := e.playlist(base, 3)
		code, init, _ := e.get(base + "init.mp4")
		if code != 200 || !strings.Contains(init[:16], "ftyp") {
			t.Fatalf("%s init.mp4: %d", base, code)
		}
		media := []byte(init)
		for _, seg := range segRe.FindAllString(pl, -1) {
			code, b, _ := e.get(base + seg)
			if code != 200 {
				t.Fatalf("%s%s: %d", base, seg, code)
			}
			media = append(media, b...)
		}
		probe(t, media, "h264", "aac")
	}
}

func TestLowLatencyPlaylist(t *testing.T) {
	e := newEnv(t, Options{HLS: hls.Options{SegmentDuration: 400 * time.Millisecond, PartDuration: 120 * time.Millisecond}},
		map[string]relay.Config{"cam": {URL: "rtsp://cam/1"}})
	pl := e.playlist("/stream/hls/cam/", 1)
	for _, want := range []string{"#EXT-X-PART-INF:PART-TARGET=0.12000", "#EXT-X-PRELOAD-HINT", "CAN-BLOCK-RELOAD=YES"} {
		if !strings.Contains(pl, want) {
			t.Errorf("no %q in\n%s", want, pl)
		}
	}
	code, page, _ := e.get("/stream/player/cam")
	if code != 200 || !regexp.MustCompile(`LOW_LATENCY = \s*true`).MatchString(page) {
		t.Errorf("player page: %d, low latency not set", code)
	}
}

func TestErrors(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{"down": {URL: "rtsp://offline/1"}})
	if code, _, _ := e.get("/stream/hls/nope/index.m3u8"); code != http.StatusNotFound {
		t.Errorf("unknown stream: %d", code)
	}
	code, body, _ := e.get("/stream/hls/down/index.m3u8")
	if code != http.StatusBadGateway || !strings.Contains(body, "connection refused") {
		t.Errorf("offline camera: %d %s", code, body)
	}
	if code, _, _ := e.get("/stream/url"); code != http.StatusBadRequest {
		t.Errorf("no url: %d", code)
	}
}

func TestByURL(t *testing.T) {
	e := newEnv(t, Options{}, nil)
	code, body, _ := e.get("/stream/url?url=rtsp%3A%2F%2Fuser%3Apass%40cam%2F9")
	var res struct{ Playlist string }
	if code != 200 || json.Unmarshal([]byte(body), &res) != nil || !strings.HasPrefix(res.Playlist, "/stream/hls/url-") {
		t.Fatalf("/stream/url: %d %s", code, body)
	}
	if strings.Contains(res.Playlist, "pass") {
		t.Errorf("credentials in the playlist address: %s", res.Playlist)
	}
	e.playlist(strings.TrimSuffix(res.Playlist, "index.m3u8"), 2)
	// URL streams are not listed
	_, list, _ := e.get("/streams")
	if list != "[]\n" {
		t.Errorf("/streams = %s", list)
	}
}

func TestSessionStopsWhenIdle(t *testing.T) {
	e := newEnv(t, Options{IdleTimeout: 300 * time.Millisecond}, map[string]relay.Config{"lazy": {URL: "rtsp://cam/1", OnDemand: true}})
	e.playlist("/stream/hls/lazy/", 1)
	if n := e.s.sessions.count(); n != 1 {
		t.Fatalf("%d sessions", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.s.sessions.count() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("session still running without requests")
		}
		time.Sleep(50 * time.Millisecond)
	}
	st, _ := e.hub.Get("lazy")
	for st.Running() {
		if time.Now().After(deadline) {
			t.Fatal("on-demand camera still connected")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// and it starts again
	e.playlist("/stream/hls/lazy/", 1)
}

func TestPages(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{
		"b": {URL: "rtsp://cam/1", OnDemand: true},
		"a": {URL: "rtsp://cam/2", OnDemand: true},
	})
	if code, _, h := e.get("/"); code != http.StatusFound || h.Get("Location") != "/stream/player/a" {
		t.Errorf("/ -> %d %s", code, h.Get("Location"))
	}
	if code, _, h := e.get("/player/b"); code != http.StatusFound || h.Get("Location") != "/stream/player/b" {
		t.Errorf("legacy player -> %d %s", code, h.Get("Location"))
	}
	for path, want := range map[string]string{
		"/stream/player/a":              `window.PLAYLIST = "/stream/hls/a/index.m3u8"`,
		"/stream/player/a?embed=1":      "overflow-hidden",
		"/?url=rtsp%3A%2F%2Fx%2F1":      `window.RTSP_URL = "rtsp://x/1"`,
		"/grid":                         `/stream/player/b?embed=1`,
		"/static/js/app.js":             "lowLatencyMode",
		"/static/js/hls.light.min.js":   "Hls",
		"/static/css/app.css":           "tailwindcss",
		"/static/js/hls.js-LICENSE.txt": "Apache License",
	} {
		code, body, _ := e.get(path)
		if code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%s: %d, no %q", path, code, want)
		}
	}
	var list []StreamInfo
	_, body, _ := e.get("/streams")
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 2 || list[0].Playlist != "/stream/hls/a/index.m3u8" {
		t.Errorf("/streams = %s", body)
	}
}

func TestCORS(t *testing.T) {
	e := newEnv(t, Options{CORSOrigins: []string{"https://app.example"}}, map[string]relay.Config{"cam": {URL: "rtsp://cam/1"}})
	for origin, want := range map[string]string{"https://app.example": "https://app.example", "https://evil.example": ""} {
		req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/stream/hls/cam/index.m3u8", nil)
		req.Header.Set("Origin", origin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Header.Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("origin %s: Allow-Origin %q", origin, got)
		}
	}
	e2 := newEnv(t, Options{}, nil)
	_, _, h := e2.get("/streams")
	if h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("default CORS: %v", h)
	}
}
