package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
)

// fixture is a short clip split into whole frames, as the relay delivers
// them: video track 0, audio track 1.
type fixture struct {
	codecs  []av.CodecData
	packets []av.Packet // interleaved by time
}

// loadVideo reads an Annex B file with one AUD per frame (25 fps).
func loadVideo(t testing.TB, file string, h265 bool) (av.CodecData, []av.Packet) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	nalus, _ := h264parser.SplitNALUs(raw)
	var params [3][]byte
	var pkts []av.Packet
	var au [][]byte
	key := false
	flush := func() {
		if len(au) == 0 {
			return
		}
		var b []byte
		for _, n := range au {
			b = append(b, 0, 0, 0, 1)
			b = append(b, n...)
		}
		pkts = append(pkts, av.Packet{IsKeyFrame: key, Data: b, Time: time.Duration(len(pkts)) * 40 * time.Millisecond, Duration: 40 * time.Millisecond})
		au, key = nil, false
	}
	for _, n := range nalus {
		if h265 {
			switch typ := (n[0] >> 1) & 0x3f; {
			case typ == h265parser.NAL_UNIT_ACCESS_UNIT_DELIMITER:
				flush()
			case typ >= 32 && typ <= 34:
				params[typ-32] = n
			case typ < 32:
				key = key || (typ >= 16 && typ <= 21)
				au = append(au, n)
			}
			continue
		}
		switch typ := n[0] & 0x1f; typ {
		case 9:
			flush()
		case 7:
			params[0] = n
		case 8:
			params[1] = n
		case 1, 5:
			key = key || typ == 5
			au = append(au, n)
		}
	}
	flush()
	var cd av.CodecData
	if h265 {
		cd, err = h265parser.NewCodecDataFromVPSAndSPSAndPPS(params[0], params[1], params[2])
	} else {
		cd, err = h264parser.NewCodecDataFromSPSAndPPS(params[0], params[1])
	}
	if err != nil {
		t.Fatal(err)
	}
	return cd, pkts
}

func loadAAC(t testing.TB) (av.CodecData, []av.Packet) {
	t.Helper()
	raw, err := os.ReadFile("testdata/test.aac")
	if err != nil {
		t.Fatal(err)
	}
	var cd aacparser.CodecData
	var pkts []av.Packet
	samples := 0
	for len(raw) > 0 {
		cfg, hdr, flen, n, err := aacparser.ParseADTSHeader(raw)
		if err != nil {
			t.Fatal(err)
		}
		if cd.ConfigBytes == nil {
			if cd, err = aacparser.NewCodecDataFromMPEG4AudioConfig(cfg); err != nil {
				t.Fatal(err)
			}
		}
		pkts = append(pkts, av.Packet{Idx: 1, Data: raw[hdr:flen], Time: time.Duration(samples) * time.Second / time.Duration(cd.SampleRate())})
		samples += n
		raw = raw[flen:]
	}
	return cd, pkts
}

func loadFixture(t testing.TB, h265 bool) fixture {
	file := "test.h264"
	if h265 {
		file = "test.h265"
	}
	v, vp := loadVideo(t, file, h265)
	a, ap := loadAAC(t)
	f := fixture{codecs: []av.CodecData{v, a}}
	for len(vp) > 0 || len(ap) > 0 {
		if len(ap) > 0 && (len(vp) == 0 || ap[0].Time < vp[0].Time) {
			f.packets, ap = append(f.packets, ap[0]), ap[1:]
		} else {
			f.packets, vp = append(f.packets, vp[0]), vp[1:]
		}
	}
	return f
}
