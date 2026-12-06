package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cfg, warnings, err := Parse([]byte(`{
	  "server": {"http_port": "8083", "cross_origin_domains": ["https://app.example"],
	             "segment_duration": 4, "segments": 5, "part_duration": 0.5},
	  "streams": {
	    "cam": {"url": "rtsps://user:pass@10.0.0.2/stream1", "on_demand": true, "disable_audio": true,
	            "debug": true, "udp": true, "insecure_tls": true}
	  }
	}`))
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Parse: %v %v", err, warnings)
	}
	if cfg.Server.HTTPPort != ":8083" {
		t.Errorf("bare port not normalized: %q", cfg.Server.HTTPPort)
	}
	if s := cfg.Server; s.CrossOriginDomains[0] != "https://app.example" || s.SegmentDuration != 4 || s.Segments != 5 || s.PartDuration != 0.5 {
		t.Errorf("server = %+v", cfg.Server)
	}
	if c := cfg.Streams["cam"]; !c.OnDemand || !c.DisableAudio || !c.Debug || !c.UDP || !c.InsecureTLS || c.URL == "" {
		t.Errorf("stream = %+v", c)
	}
}

func TestParseWarnsOnUnknownKeys(t *testing.T) {
	_, warnings, err := Parse([]byte(`{"streams": {"cam": {"url": "rtsp://x", "audio": true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], `"audio"`) {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestParseErrors(t *testing.T) {
	for name, data := range map[string]string{
		"syntax":        `{"streams": }`,
		"no url":        `{"streams": {"cam": {}}}`,
		"empty name":    `{"streams": {" ": {"url": "rtsp://x"}}}`,
		"short segment": `{"server": {"segment_duration": 0.2}}`,
		"few segments":  `{"server": {"segments": 1}}`,
		"long part":     `{"server": {"segment_duration": 2, "part_duration": 1.5}}`,
		"tiny part":     `{"server": {"part_duration": 0.01}}`,
	} {
		if _, _, err := Parse([]byte(data)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestDefaults(t *testing.T) {
	cfg, _, err := Parse([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if s := cfg.Server; s.HTTPPort != DefaultAddr || cfg.Streams == nil || s.SegmentDuration != DefaultSegment || s.Segments != DefaultSegments || s.PartDuration != DefaultPart {
		t.Fatalf("defaults = %+v", cfg)
	}
	for in, want := range map[string]string{"": ":8083", "9000": ":9000", ":9000": ":9000", "127.0.0.1:80": "127.0.0.1:80"} {
		if got := NormalizeAddr(in); got != want {
			t.Errorf("NormalizeAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte(`{"streams": {"cam": {"url": "rtsp://x"}}}`), 0o600)
	cfg, _, err := Load(path)
	if err != nil || cfg.Streams["cam"].URL != "rtsp://x" {
		t.Fatalf("Load = %+v, %v", cfg, err)
	}
	if _, _, err := Load(filepath.Join(t.TempDir(), "missing.json")); !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestShippedConfigIsValid(t *testing.T) {
	_, warnings, err := Load("../../config.json")
	if err != nil || len(warnings) != 0 {
		t.Fatalf("config.json: %v %v", err, warnings)
	}
}
