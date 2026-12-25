// Package server is the HTTP side: the player pages, the stream list and
// the HLS playlists and segments.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/deepch/vdk/av/relay"
	"github.com/deepch/vdk/format/hls"
)

// Options configure the server.
type Options struct {
	// HLS are the segment settings.
	HLS hls.Options
	// CORSOrigins are the allowed origins. Empty allows any origin.
	CORSOrigins []string
	// Web holds templates/ and static/. Nil serves the API only.
	Web fs.FS
	// IdleTimeout stops packaging a stream nobody has requested anything
	// of for this long. Default 30s.
	IdleTimeout time.Duration
	// NoPacketTimeout ends a session whose camera sent nothing for this
	// long; the next request starts again. Default 30s.
	NoPacketTimeout time.Duration
}

// Server serves HTTP. Create it with New.
type Server struct {
	hub      *relay.Hub
	opts     Options
	tmpl     *template.Template
	mux      *http.ServeMux
	sessions *sessions

	mu   sync.Mutex
	urls map[string]registration // id -> RTSP URL for streams played by URL
}

// New builds the handler. Sessions end when ctx is cancelled.
func New(ctx context.Context, hub *relay.Hub, opts Options) (*Server, error) {
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = 30 * time.Second
	}
	if opts.NoPacketTimeout <= 0 {
		opts.NoPacketTimeout = 30 * time.Second
	}
	s := &Server{
		hub:      hub,
		opts:     opts,
		mux:      http.NewServeMux(),
		sessions: newSessions(ctx, opts.HLS, opts.IdleTimeout, opts.NoPacketTimeout),
		urls:     map[string]registration{},
	}
	s.mux.HandleFunc("GET /streams", s.list)
	s.mux.HandleFunc("GET /stream/url", s.byURL)
	s.mux.HandleFunc("GET /stream/hls/{uuid}/{file...}", s.media)
	// The playlist address of the previous versions.
	s.mux.HandleFunc("GET /play/hls/{uuid}/{file...}", s.media)
	if opts.Web != nil {
		tmpl, err := template.ParseFS(opts.Web, "templates/*.tmpl")
		if err != nil {
			return nil, err
		}
		static, err := fs.Sub(opts.Web, "static")
		if err != nil {
			return nil, err
		}
		s.tmpl = tmpl
		s.mux.HandleFunc("GET /{$}", s.index)
		s.mux.HandleFunc("GET /stream/player/{uuid}", s.player)
		s.mux.HandleFunc("GET /player/{uuid}", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/stream/player/"+url.PathEscape(r.PathValue("uuid")), http.StatusFound)
		})
		s.mux.HandleFunc("GET /grid", s.grid)
		s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	}
	s.sessions.wg.Add(1)
	go s.reap()
	return s, nil
}

// Wait returns when every session has stopped (after ctx is cancelled).
func (s *Server) Wait() { s.sessions.wait() }

// ServeHTTP applies CORS and routes the request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if origin := r.Header.Get("Origin"); len(s.opts.CORSOrigins) == 0 {
		h.Set("Access-Control-Allow-Origin", "*")
	} else if origin != "" && (slices.Contains(s.opts.CORSOrigins, origin) || slices.Contains(s.opts.CORSOrigins, "*")) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Credentials", "true")
		h.Add("Vary", "Origin")
	}
	h.Set("Access-Control-Allow-Headers", "Origin, X-Requested-With, Content-Type, Accept, Authorization, Range")
	h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) names() []string {
	names := s.hub.Names()
	// streams played by URL are not in the list
	names = slices.DeleteFunc(names, func(n string) bool { return strings.Contains(n, "://") })
	sort.Strings(names)
	return names
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	names := s.names()
	w.Header().Set("Cache-Control", "no-store")
	u := r.URL.Query().Get("url")
	if len(names) > 0 && u == "" {
		// 302, not 301: browsers cache 301 forever and the list may change.
		http.Redirect(w, r, "/stream/player/"+url.PathEscape(names[0]), http.StatusFound)
		return
	}
	s.render(w, "player.tmpl", map[string]any{"URL": u, "Streams": names, "LowLatency": s.opts.HLS.PartDuration > 0})
}

func (s *Server) player(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("uuid")
	if _, ok := s.hub.Get(name); !ok {
		http.Error(w, relay.ErrNotFound.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "player.tmpl", map[string]any{
		"Stream":     name,
		"Playlist":   "/stream/hls/" + url.PathEscape(name) + "/index.m3u8",
		"Streams":    s.names(),
		"Embed":      r.URL.Query().Has("embed"),
		"LowLatency": s.opts.HLS.PartDuration > 0,
	})
}

// grid shows every stream, or those in ?streams=a,b, on one page.
func (s *Server) grid(w http.ResponseWriter, r *http.Request) {
	names := s.names()
	if want := r.URL.Query().Get("streams"); want != "" {
		var picked []string
		for _, n := range strings.Split(want, ",") {
			if _, ok := s.hub.Get(n); ok {
				picked = append(picked, n)
			}
		}
		names = picked
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "grid.tmpl", map[string]any{"Streams": names})
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("http: render %s: %v", name, err)
	}
}

// StreamInfo is an element of GET /streams.
type StreamInfo struct {
	Name     string `json:"name"`
	Playlist string `json:"playlist"`
	OnDemand bool   `json:"on_demand"`
	Running  bool   `json:"running"`
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	out := []StreamInfo{}
	for _, n := range s.names() {
		st, ok := s.hub.Get(n)
		if !ok {
			continue
		}
		out = append(out, StreamInfo{Name: n, Playlist: "/stream/hls/" + url.PathEscape(n) + "/index.m3u8", OnDemand: st.OnDemand(), Running: st.Running()})
	}
	writeJSON(w, http.StatusOK, out)
}

// byURL registers an RTSP URL and returns its playlist address. HLS needs
// a path per stream (segment addresses are relative to the playlist), so
// the URL gets an id: a hash, which keeps it out of logs and links.
func (s *Server) byURL(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("url")
	if u == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "url is required"})
		return
	}
	sum := sha256.Sum256([]byte(u))
	id := "url-" + hex.EncodeToString(sum[:8])
	if !s.register(id, u) {
		http.Error(w, "dynamic URL limit reached", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"playlist": "/stream/hls/" + id + "/index.m3u8"})
}

// media serves index.m3u8, init.mp4 and the segments of a stream.
func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("uuid")
	st, ok := s.hub.Get(id)
	if !ok {
		u, isURL := s.resolve(id)
		if !isURL {
			http.Error(w, relay.ErrNotFound.Error(), http.StatusNotFound)
			return
		}
		st = s.hub.Ephemeral(u)
	}
	m, err := s.sessions.muxer(r.Context(), id, st)
	if err != nil {
		http.Error(w, err.Error(), statusOf(err))
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + r.PathValue("file")
	m.ServeHTTP(w, r2)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func statusOf(err error) int {
	switch {
	case errors.Is(err, relay.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, hls.ErrNoVideo):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, relay.ErrNotReady), errors.Is(err, ErrNoPackets):
		return http.StatusBadGateway
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}
