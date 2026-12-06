// Package config loads the server settings and the list of RTSP streams.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Config is the content of config.json.
type Config struct {
	Server  Server            `json:"server"`
	Streams map[string]Stream `json:"streams"`
}

// Server holds the HTTP and HLS settings.
type Server struct {
	// HTTPPort is the listen address, ":8083" or "127.0.0.1:8083".
	// A bare port such as "8083" is accepted too.
	HTTPPort string `json:"http_port"`
	// CrossOriginDomains lists origins allowed by CORS, for players on
	// other sites. Empty means any origin.
	CrossOriginDomains []string `json:"cross_origin_domains"`
	// SegmentDuration is the minimum segment length in seconds; a segment
	// ends at the first key frame after it. Default DefaultSegment.
	SegmentDuration float64 `json:"segment_duration"`
	// Segments is the number of segments in the playlist. Default
	// DefaultSegments.
	Segments int `json:"segments"`
	// PartDuration in seconds turns on Low-Latency HLS parts. 0 is off.
	PartDuration float64 `json:"part_duration"`
}

// Defaults of the HLS settings.
const (
	DefaultSegment  = 2.0
	DefaultSegments = 6
	DefaultPart     = 0.0
)

// Stream describes one RTSP source.
type Stream struct {
	URL          string `json:"url"`
	OnDemand     bool   `json:"on_demand"`
	DisableAudio bool   `json:"disable_audio"`
	Debug        bool   `json:"debug"`
	// UDP asks the camera for RTP over UDP instead of TCP.
	UDP bool `json:"udp"`
	// InsecureTLS accepts any certificate for rtsps:// (self-signed cameras).
	InsecureTLS bool `json:"insecure_tls"`
}

// DefaultAddr is used when no listen address is configured.
const DefaultAddr = ":8083"

// Load reads and validates a JSON config file. Unknown keys are not an
// error, they are returned as warnings so a typo does not go unnoticed.
func Load(path string) (*Config, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return Parse(data)
}

// Parse decodes and validates config JSON.
func Parse(data []byte) (*Config, []string, error) {
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, nil, fmt.Errorf("config: %w", err)
	}
	var warnings []string
	strict := json.NewDecoder(bytes.NewReader(data))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&Config{}); err != nil {
		warnings = append(warnings, "config: "+err.Error())
	}
	if err := cfg.Normalize(); err != nil {
		return nil, warnings, err
	}
	return &cfg, warnings, nil
}

// Normalize fills defaults and checks the values.
func (c *Config) Normalize() error {
	c.Server.HTTPPort = NormalizeAddr(c.Server.HTTPPort)
	if c.Streams == nil {
		c.Streams = map[string]Stream{}
	}
	var errs []error
	s := &c.Server
	if s.SegmentDuration == 0 {
		s.SegmentDuration = DefaultSegment
	}
	if s.Segments == 0 {
		s.Segments = DefaultSegments
	}
	if s.PartDuration == 0 {
		s.PartDuration = DefaultPart
	}
	if s.SegmentDuration < 0.5 || s.SegmentDuration > 30 {
		errs = append(errs, fmt.Errorf("config: segment_duration %g must be between 0.5 and 30 seconds", s.SegmentDuration))
	}
	if s.Segments < 2 || s.Segments > 100 {
		errs = append(errs, fmt.Errorf("config: segments %d must be between 2 and 100", s.Segments))
	}
	if s.PartDuration < 0 || (s.PartDuration > 0 && (s.PartDuration < 0.1 || s.PartDuration > s.SegmentDuration/2)) {
		errs = append(errs, fmt.Errorf("config: part_duration %g must be 0 (off) or between 0.1 s and half the segment_duration", s.PartDuration))
	}
	for name, st := range c.Streams {
		if strings.TrimSpace(name) == "" {
			errs = append(errs, errors.New("config: stream with empty name"))
		}
		if strings.TrimSpace(st.URL) == "" {
			errs = append(errs, fmt.Errorf("config: stream %q has no url", name))
		}
	}
	return errors.Join(errs...)
}

// NormalizeAddr turns "8083" into ":8083" and "" into DefaultAddr.
func NormalizeAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return DefaultAddr
	}
	if !strings.Contains(addr, ":") {
		return ":" + addr
	}
	return addr
}
