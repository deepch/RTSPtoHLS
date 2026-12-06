# RTSPtoHLS

Serve RTSP cameras as HLS: a playlist any browser, smart TV, VLC or
ffmpeg can open. The server repackages the camera's H.264/H.265 and AAC
into fragmented MP4 segments without decoding them. One small Go binary,
no ffmpeg, plain HTTP that works through CDNs and proxies.

> Sub-second latency: [RTSPtoWebRTC](https://github.com/deepch/RTSPtoWebRTC)
> or [RTSPtoWSMP4f](https://github.com/deepch/RTSPtoWSMP4f). About one
> second with HLS: [RTSPtoHLSLL](https://github.com/deepch/RTSPtoHLSLL).

<p align="center">
  <img src="doc/img/desktop-player.jpg" alt="Player in a desktop browser" width="74%">
  &nbsp;
  <img src="doc/img/mobile-player.jpg" alt="Player on a phone" width="22%">
</p>

- **Standard HLS.** `http://server:8083/stream/hls/{name}/index.m3u8`
  plays in Safari and iPhones natively, everywhere else with hls.js, and
  in VLC, ffmpeg, Kodi and TV apps.
- **H.264, H.265, AAC, Opus** in fMP4 (CMAF) segments that start at key
  frames. G.711 audio is dropped and the video still plays.
- **Low-Latency HLS** with one setting (`part_duration`): parts and
  blocking playlist reloads bring the delay to about one second.
- **On demand.** A camera is packaged only while someone fetches its
  playlist, and on-demand cameras are disconnected 20 s later.
- **Built-in player.** Camera list, play by URL, grid, embed mode, sound,
  snapshot, PiP; CORS for players on other sites.

| Guide | Architecture | API |
|---|---|---|
| [install, recipes, players, embedding, troubleshooting](doc/guide.md) | [diagrams of the data flow and lifecycle](doc/architecture.md) | [playlist and segment URLs, errors, examples](doc/api.md) |

## Quick start

Requires Go 1.26 or newer.

```bash
git clone https://github.com/deepch/RTSPtoHLS
cd RTSPtoHLS
# put your camera URL into config.json
go run .
```

Open <http://127.0.0.1:8083>, or play
`http://127.0.0.1:8083/stream/hls/{name}/index.m3u8` in any HLS player.
The web UI is embedded into the binary:

```bash
CGO_ENABLED=0 go build -o rtsptohls .
./rtsptohls -config /etc/rtsptohls.json
```

Docker:

```bash
docker build -t rtsptohls .
docker run -p 8083:8083 -v $PWD/config.json:/app/config.json rtsptohls
```

## How it works

```mermaid
flowchart LR
    cam["camera"] -- "RTSP" --> hub["relay.Hub<br/>one session per camera"]
    hub --> mux["hls.Muxer<br/>fMP4 segments"]
    mux -- "index.m3u8" --> p1["browser / TV / VLC"]
    mux -- "seg/N.m4s" --> p2["browser / TV / VLC"]
```

1. A player asks for `index.m3u8`. The first request starts packaging the
   stream (and connects an on-demand camera); it is answered once the
   first segment exists.
2. Every packet goes into a [vdk `format/hls`](https://github.com/deepch/vdk)
   muxer. A segment ends at the first key frame after `segment_duration`,
   so each one starts with a key frame and plays on its own.
3. The playlist keeps the last `segments` segments; players reload it and
   fetch new segments.
4. When nobody has requested anything for 30 s the packaging stops.

| Package | Job |
|---|---|
| `internal/config` | `config.json`: parse, defaults, validation |
| `internal/server` | pages, playlists and segments, one HLS session per watched stream |
| vdk `av/relay` | RTSP sessions, reconnects, fan-out |
| vdk `format/hls` | segmenting, playlists, LL-HLS parts and blocking reloads |

## Configuration

```json
{
  "server": {
    "http_port": ":8083",
    "cross_origin_domains": [],
    "segment_duration": 2,
    "segments": 6,
    "part_duration": 0
  },
  "streams": {
    "garage": {
      "url": "rtsp://user:password@192.168.1.10:554/Streaming/Channels/101",
      "on_demand": true,
      "disable_audio": false,
      "udp": false,
      "insecure_tls": false,
      "debug": false
    }
  }
}
```

| Key | Meaning |
|---|---|
| `http_port` | listen address, `:8083` or `127.0.0.1:8083` |
| `cross_origin_domains` | origins allowed to load the playlists from other sites (CORS). Empty: any origin |
| `segment_duration` | minimum segment length in seconds, 0.5–30, default 2. A segment ends at the first key frame after it, so the camera's key frame interval matters too |
| `segments` | segments in the playlist, 2–100, default 6 |
| `part_duration` | seconds; turns on Low-Latency HLS parts, e.g. `0.2`. Default 0 (off) |
| `url` | `rtsp://` or `rtsps://` URL. Percent-encode special characters in the password (`@` → `%40`). Vendor URLs: [guide](doc/guide.md#camera-urls) |
| `on_demand` | connect to the camera only while somebody watches |
| `disable_audio` | do not set up the audio track |
| `udp` | ask the camera for RTP over UDP instead of TCP |
| `insecure_tls` | `rtsps://`: accept the camera's self-signed certificate |
| `debug` | log the RTSP dialogue |

Unknown keys are reported at start-up. Without a config file the server
starts with no cameras (play by URL only); `-listen :8083` sets the
address, `-config path` selects the file.

## Endpoints

| Request | Answer |
|---|---|
| `GET /stream/hls/{name}/index.m3u8` | the playlist; `init.mp4`, `seg/N.m4s` and `part/N.M.m4s` next to it |
| `GET /play/hls/{name}/index.m3u8` | the same, at the address of earlier versions |
| `GET /streams` | the streams and their playlist URLs as JSON |
| `GET /stream/url?url=rtsp://...` | `{"playlist": "/stream/hls/url-.../index.m3u8"}` for any RTSP URL |
| `GET /stream/player/{name}` | player page; `?embed=1` is the bare player for an `<iframe>` |
| `GET /grid` | every camera on one page; `?streams=a,b` picks some |

Details and examples: [doc/api.md](doc/api.md). `/stream/url` connects to
whatever URL the client sends; do not expose it to untrusted networks.

## Limitations

- **Latency.** Plain HLS plays about two segments behind live: 2–6 s
  depending on `segment_duration` and the camera's key frame interval.
  Set `part_duration` for about 1 s, or use RTSPtoWebRTC for less.
- **Codecs.** Video: H.264, H.265. Audio: AAC, Opus. G.711 is dropped;
  MJPEG is not supported. H.265 plays in Safari, and in Chrome/Edge with a
  hardware decoder.
- **Segments are fMP4**, not MPEG-TS (HLS version 7). Every current
  player supports them; very old set-top boxes may not.
- **No recording, no DVR window** beyond the segments in the playlist.

## Development

```bash
go test -race ./...
```

The tests run the server against a fake camera, fetch playlists and
segments over HTTP and check the media with `ffprobe` when it is
installed.

## License

MIT. The player uses [hls.js](https://github.com/video-dev/hls.js)
(Apache 2.0, [license](web/static/js/hls.js-LICENSE.txt)).
Authors: [deepch](https://github.com/deepch) (streaming),
[vdalex25](https://github.com/vdalex25) (web).
