# HTTP API

Everything is plain HTTP GET on one port. There is no authentication; put
the server behind a proxy that adds it (see the
[guide](guide.md#behind-a-reverse-proxy)).

- [Flow](#flow)
- [Playlist and media](#playlist-and-media)
- [Low-Latency HLS](#low-latency-hls)
- [Errors](#errors)
- [GET /streams](#get-streams)
- [GET /stream/url](#get-streamurl)
- [Players](#players)
- [CORS](#cors)

## Flow

```mermaid
sequenceDiagram
    autonumber
    participant P as Player
    participant S as Server
    participant C as Camera
    P->>S: GET /stream/hls/garage/index.m3u8
    S->>C: RTSP DESCRIBE, SETUP, PLAY (if not running)
    C-->>S: frames
    Note over S: first segment complete
    S-->>P: playlist
    P->>S: GET init.mp4
    loop every segment
        P->>S: GET seg/N.m4s
        P->>S: GET index.m3u8 (reload)
    end
    Note over S: 30 s without requests: stop packaging
```

## Playlist and media

| URL | Content |
|---|---|
| `/stream/hls/{name}/index.m3u8` | media playlist (`application/vnd.apple.mpegurl`) |
| `/stream/hls/{name}/init.mp4` | init segment: `ftyp` + `moov`, one video and at most one audio track |
| `/stream/hls/{name}/seg/{N}.m4s` | media segment N: `moof` + `mdat`, starts with a key frame |
| `/stream/hls/{name}/part/{N}.{M}.m4s` | part M of segment N (Low-Latency HLS only) |
| `/play/hls/{name}/...` | the same, under the path of earlier versions |

A playlist without Low-Latency HLS:

```
#EXTM3U
#EXT-X-VERSION:7
#EXT-X-TARGETDURATION:2
#EXT-X-MEDIA-SEQUENCE:41
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-MAP:URI="init.mp4"
#EXT-X-PROGRAM-DATE-TIME:2026-12-06T10:52:39.780Z
#EXTINF:2.00000,
seg/41.m4s
...
```

The first playlist request of a stream that is not being packaged yet
waits until the first segment exists (up to about 15 s while the camera
connects). `EXT-X-PROGRAM-DATE-TIME` is the server's clock when the
segment's first frame arrived.

## Low-Latency HLS

With `part_duration` set, the playlist also lists parts of the newest
segments and announces the next one:

```
#EXT-X-VERSION:9
#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=YES,PART-HOLD-BACK=0.60000
#EXT-X-PART-INF:PART-TARGET=0.20000
...
#EXT-X-PART:DURATION=0.20000,INDEPENDENT=YES,URI="part/57.0.m4s"
#EXT-X-PART:DURATION=0.20000,URI="part/57.1.m4s"
#EXT-X-PRELOAD-HINT:TYPE=PART,URI="part/57.2.m4s"
```

- `index.m3u8?_HLS_msn=57&_HLS_part=2` waits until part 2 of segment 57
  exists, then returns the playlist (at most three target durations, then
  503). An `_HLS_msn` more than two segments ahead is answered with 400.
- A request for the part in `PRELOAD-HINT` waits for it in the same way.

## Errors

| Status | Meaning |
|---|---|
| 404 | no such stream, or a segment that is no longer kept |
| 415 | no H.264/H.265 video in the stream |
| 502 | camera not reachable; the body has the camera error, e.g. `stream codecs are not ready: ... 401 Unauthorized` |
| 503 | the playlist or part did not appear in time, or the stream is restarting |

After a failed start the error is repeated for 5 s before the camera is
dialed again, so a retrying player does not hammer it.

## GET /streams

```bash
curl http://127.0.0.1:8083/streams
```

```json
[
  {"name": "front-door", "playlist": "/stream/hls/front-door/index.m3u8", "on_demand": false, "running": true},
  {"name": "garage", "playlist": "/stream/hls/garage/index.m3u8", "on_demand": true, "running": false}
]
```

`running` is true while the server is connected or connecting to the
camera.

## GET /stream/url

```bash
curl 'http://127.0.0.1:8083/stream/url?url=rtsp%3A%2F%2Fadmin%3Apass%40192.168.1.10%2Fstream1'
```

```json
{"playlist": "/stream/hls/url-3f9a1c0d2b7e4a61/index.m3u8"}
```

**After v1.0.0.** The server keeps up to 1024 dynamic URLs. A link expires after 24 hours
without a request or active session. Register the same URL again to restore
the same link. At capacity, new URLs receive HTTP 503. Configured streams
do not count toward this limit.

The id is a hash of the URL, so the camera's password does not appear in
playlist addresses or logs of players. The stream is on demand.

## Players

| Player | How |
|---|---|
| Safari, iPhone, iPad | `<video src="http://server:8083/stream/hls/garage/index.m3u8">` |
| Chrome, Firefox, Edge, Android | [hls.js](https://github.com/video-dev/hls.js) |
| VLC, mpv, ffplay | open the playlist URL |
| ffmpeg | `ffmpeg -i http://server:8083/stream/hls/garage/index.m3u8 -c copy out.mp4` |

```html
<video id="v" autoplay muted playsinline controls></video>
<script src="https://cdn.jsdelivr.net/npm/hls.js@1.7.4/dist/hls.light.min.js"></script>
<script>
const src = 'http://192.168.1.20:8083/stream/hls/front-door/index.m3u8';
const video = document.getElementById('v');
if (Hls.isSupported()) {
  const hls = new Hls({ lowLatencyMode: true }); // harmless without parts
  hls.loadSource(src);
  hls.attachMedia(video);
} else {
  video.src = src; // Safari
}
</script>
```

[`web/static/js/app.js`](../web/static/js/app.js) adds retries, error
messages and statistics.

## CORS

With `cross_origin_domains` empty, every response carries
`Access-Control-Allow-Origin: *`, so players on any site can load the
streams. With a list, only those origins get the header:

```json
"cross_origin_domains": ["https://dashboard.example.com"]
```
