package server

import (
	"bytes"
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/av/relay"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
	"github.com/deepch/vdk/format/hls"
)

// ErrCodecsChanged means the camera now sends different codecs; the
// session restarts with a new init segment.
var ErrCodecsChanged = errors.New("stream codecs changed")

// session packages one stream as HLS while players fetch it. It
// subscribes to the stream when the first request comes and stops when
// nobody has asked for anything for idleTimeout.
type session struct {
	name   string
	stream *relay.Stream
	opts   hls.Options
	idle   time.Duration
	silent time.Duration // no packets for this long ends the session

	mu         sync.Mutex
	muxer      *hls.Muxer
	err        error // why the last start failed
	failedAt   time.Time
	ready      chan struct{} // closed when muxer or err is set
	lastAccess time.Time
	running    bool
}

// sessions holds the sessions by stream name.
type sessions struct {
	ctx    context.Context
	opts   hls.Options
	idle   time.Duration
	silent time.Duration

	mu   sync.Mutex
	byID map[string]*session
	wg   sync.WaitGroup
}

func newSessions(ctx context.Context, opts hls.Options, idle, silent time.Duration) *sessions {
	return &sessions{ctx: ctx, opts: opts, idle: idle, silent: silent, byID: map[string]*session{}}
}

// muxer returns the running muxer of the stream, starting the session if
// needed and waiting until the first codecs are known.
func (ss *sessions) muxer(ctx context.Context, id string, st *relay.Stream) (*hls.Muxer, error) {
	ss.mu.Lock()
	s, ok := ss.byID[id]
	if !ok {
		s = &session{name: id, stream: st, opts: ss.opts, idle: ss.idle, silent: ss.silent}
		ss.byID[id] = s
	}
	s.mu.Lock()
	s.lastAccess = time.Now()
	// A camera that just failed is not dialed again for every request of
	// the player; the error is repeated for a few seconds.
	if !s.running && s.err != nil && time.Since(s.failedAt) < failCache {
		err := s.err
		s.mu.Unlock()
		ss.mu.Unlock()
		return nil, err
	}
	if !s.running {
		s.stream = st // a stream played by URL may have been recreated
		s.running = true
		s.ready = make(chan struct{})
		s.muxer, s.err = nil, nil
		ss.wg.Add(1)
		go func() {
			defer ss.wg.Done()
			s.run(ss.ctx)
			ss.mu.Lock()
			s.mu.Lock()
			if !s.running && ss.byID[id] == s && s.err == nil {
				delete(ss.byID, id)
			}
			s.mu.Unlock()
			ss.mu.Unlock()
		}()
	}
	ready := s.ready
	s.mu.Unlock()
	ss.mu.Unlock()

	select {
	case <-ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.muxer, s.err
}

// count returns the number of running sessions.
func (ss *sessions) count() int {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	n := 0
	for _, s := range ss.byID {
		s.mu.Lock()
		if s.running {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

func (ss *sessions) wait() { ss.wg.Wait() }

// run feeds the stream into a muxer until the session is idle, the stream
// fails or ctx ends. A codec change restarts the muxer.
func (s *session) run(ctx context.Context) {
	defer func() {
		s.mu.Lock()
		s.running = false
		if s.muxer != nil {
			s.muxer.Close()
		}
		select {
		case <-s.ready:
		default:
			if s.err == nil {
				s.err = context.Canceled
			}
			close(s.ready)
		}
		s.mu.Unlock()
	}()
	for {
		err := s.feed(ctx)
		if errors.Is(err, ErrCodecsChanged) {
			log.Printf("stream %q: codecs changed, new HLS session", s.name)
			s.mu.Lock()
			s.muxer.Close()
			s.muxer = nil
			s.ready = make(chan struct{})
			s.mu.Unlock()
			continue
		}
		log.Printf("stream %q: HLS session ended: %v", s.name, err)
		return
	}
}

func (s *session) idleFor() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.lastAccess)
}

func (s *session) feed(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	codecs, err := s.stream.Codecs(cctx)
	cancel()
	if err != nil {
		s.fail(err)
		return err
	}
	m, err := hls.NewMuxer(codecs, s.opts)
	if err != nil {
		s.fail(err)
		return err
	}
	v := s.stream.Subscribe()
	defer v.Close()
	_, gen := v.Codecs()
	s.mu.Lock()
	s.muxer = m
	close(s.ready)
	s.mu.Unlock()

	check := time.NewTicker(time.Second)
	defer check.Stop()
	silence := time.NewTimer(s.silent)
	defer silence.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-check.C:
			if s.idleFor() > s.idle {
				return errors.New("no requests")
			}
		case <-silence.C:
			return ErrNoPackets
		case pkt := <-v.Packets():
			silence.Reset(s.silent)
			if now, g := v.Codecs(); g != gen && now != nil {
				if !sameCodecs(codecs, now) {
					return ErrCodecsChanged
				}
				gen = g
			}
			if err := m.WritePacket(pkt); err != nil {
				return err
			}
		}
	}
}

// failCache is how long a failed start is answered from memory.
const failCache = 5 * time.Second

func (s *session) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err, s.failedAt = err, time.Now()
	close(s.ready)
}

// ErrNoPackets means the stream sent nothing for too long.
var ErrNoPackets = errors.New("no packets from the camera")

// sameCodecs reports whether a reconnected camera sends the same tracks
// with the same parameter sets.
func sameCodecs(a, b []av.CodecData) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] == nil || b[i] == nil || a[i].Type() != b[i].Type() {
			return false
		}
		switch x := a[i].(type) {
		case h264parser.CodecData:
			if !bytes.Equal(x.AVCDecoderConfRecordBytes(), b[i].(h264parser.CodecData).AVCDecoderConfRecordBytes()) {
				return false
			}
		case h265parser.CodecData:
			if !bytes.Equal(x.AVCDecoderConfRecordBytes(), b[i].(h265parser.CodecData).AVCDecoderConfRecordBytes()) {
				return false
			}
		case aacparser.CodecData:
			if !bytes.Equal(x.MPEG4AudioConfigBytes(), b[i].(aacparser.CodecData).MPEG4AudioConfigBytes()) {
				return false
			}
		}
	}
	return true
}
