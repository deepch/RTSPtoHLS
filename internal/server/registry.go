package server

import "time"

const (
	maxDynamicURLs = 1024
	urlIdle        = 24 * time.Hour
)

type registration struct {
	url  string
	used time.Time
}

func (s *Server) register(id, url string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.urls[id]; !ok && len(s.urls) >= maxDynamicURLs {
		return false
	}
	s.urls[id] = registration{url, time.Now()}
	return true
}

func (s *Server) resolve(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.urls[id]
	if ok {
		r.used = time.Now()
		s.urls[id] = r
	}
	return r.url, ok
}

// One timer per server, including when nobody retries a failed stream.
func (s *Server) reap() {
	defer s.sessions.wg.Done()
	tick := time.NewTicker(failCache)
	defer tick.Stop()
	for {
		select {
		case <-s.sessions.ctx.Done():
			return
		case now := <-tick.C:
			s.expire(now)
		}
	}
}

func (s *Server) expire(now time.Time) {
	ss := s.sessions
	ss.mu.Lock()
	defer ss.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, session := range ss.byID {
		session.mu.Lock()
		active := session.running
		if !active && (session.err == nil || now.Sub(session.failedAt) >= failCache) {
			delete(ss.byID, id)
		}
		session.mu.Unlock()
		if active {
			if r, ok := s.urls[id]; ok {
				r.used = now
				s.urls[id] = r
			}
		}
	}
	for id, r := range s.urls {
		if now.Sub(r.used) >= urlIdle {
			delete(s.urls, id)
		}
	}
}
