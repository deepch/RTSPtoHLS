# Architecture

How RTSPtoHLS turns a camera into an HLS stream. Usage is in the
[guide](guide.md), endpoints in [api.md](api.md).

- [The big picture](#the-big-picture)
- [Packages](#packages)
- [A session](#a-session)
- [Segments and parts](#segments-and-parts)
- [Stream lifecycle](#stream-lifecycle)
- [Latency](#latency)
- [The player](#the-player)
- [Timeouts](#timeouts)

## The big picture

```mermaid
flowchart LR
    subgraph cams["Cameras"]
        c1["camera 1"]
        c2["camera 2"]
    end
    subgraph server["RTSPtoHLS"]
        direction LR
        subgraph hub["vdk av/relay Hub"]
            s1["stream 1"]
            s2["stream 2"]
        end
        m1["session 1<br/>hls.Muxer"]
        m2["session 2<br/>hls.Muxer"]
    end
    subgraph players["Players"]
        b1["browser"]
        b2["TV app"]
        b3["VLC"]
    end
    c1 -- "RTSP" --> s1 --> m1
    c2 -- "RTSP" --> s2 --> m2
    m1 -- "HTTP" --> b1 & b2
    m2 -- "HTTP" --> b3
```

Unlike a WebSocket or WebRTC server, an HLS server has no connection per
viewer: players fetch files. So there is one packaging session per
stream, shared by every player, and the number of players costs only
HTTP requests for the same bytes. That also makes HLS cacheable by a CDN.

## Packages

```mermaid
flowchart TB
    main["main.go<br/>flags, config, shutdown"]
    config["internal/config"]
    server["internal/server<br/>pages, routes, sessions"]
    relay["vdk av/relay"]
    hls["vdk format/hls"]
    fmp4["vdk format/fmp4"]
    rtsp["vdk format/rtsp"]
    main --> config & server & relay
    server --> relay & hls
    hls --> fmp4
    relay --> rtsp
```

| Package | Job |
|---|---|
| `internal/config` | parses `config.json`, fills defaults, validates the HLS settings |
| `internal/server` | routes, templates, CORS; `sessions` starts and stops one HLS session per stream |
| vdk `av/relay` | camera sessions, reconnects, GOP cache, fan-out |
| vdk `format/hls` | cuts segments and parts, writes playlists, serves them with blocking reloads |
| vdk `format/fmp4` | the boxes: init segment, `moof` + `mdat` |

## A session

```mermaid
sequenceDiagram
    autonumber
    participant P as Player
    participant H as server
    participant S as session
    participant R as relay.Stream
    P->>H: GET /stream/hls/garage/index.m3u8
    H->>S: muxer() (start if not running)
    S->>R: Codecs() (connects an on-demand camera)
    R-->>S: H.264 + AAC
    S->>S: hls.NewMuxer(codecs)
    S->>R: Subscribe()
    S-->>H: muxer
    H->>H: muxer.ServeHTTP(index.m3u8)
    Note over H: waits for the first segment
    loop packets
        R-->>S: frame
        S->>S: muxer.WritePacket
    end
    H-->>P: playlist
```

- Every request refreshes the session's *last access*. A session with no
  request for 30 s unsubscribes and closes its muxer.
- A camera reconnect with the same parameter sets continues the same
  muxer (the relay keeps the timeline continuous). Different codecs close
  it and start a new one; players reload.
- A failed start (camera unreachable, 401) is answered from memory for
  5 s, so retrying players do not dial the camera again and again.

## Segments and parts

```mermaid
flowchart LR
    pkt["video frame"] --> key{"key frame and the segment<br/>≥ segment_duration?"}
    key -- "yes" --> seg["close the segment;<br/>this frame starts the next"]
    key -- "no" --> part{"part_duration set and<br/>one more frame would<br/>overflow the part?"}
    part -- "yes" --> p["close the part"]
    part -- "no" --> q["queue the frame"]
```

- Segments start at key frames, so a segment is as long as
  `segment_duration` rounded up to the camera's key frame interval. A
  camera with a 4 s GOP makes 4 s segments whatever the setting.
- Parts (LL-HLS) are cut on frame boundaries and never exceed
  `part_duration`. The first part of a segment is marked `INDEPENDENT`.
- The playlist shows the last `segments` segments; two more stay
  downloadable for slow players.

## Stream lifecycle

```mermaid
stateDiagram-v2
    direction LR
    [*] --> Idle: on_demand
    [*] --> Connecting: always-on
    Idle --> Connecting: playlist requested
    Connecting --> Running: codecs ready
    Connecting --> Retry: dial error
    Running --> Retry: error, EOF,<br/>20 s without packets
    Retry --> Connecting: after 1 s
    Running --> Idle: on_demand,<br/>no session for 20 s
```

An always-on camera stays connected and keeps its last GOP, so the first
playlist of a new session is ready about one segment later. An on-demand
camera first has to connect and send a key frame.

## Latency

```mermaid
flowchart LR
    a["camera"] -- "0.1 s" --> b["segment<br/>being written"] -- "segment_duration" --> c["in the playlist"] -- "hls.js stays<br/>2 segments back" --> d["on screen"]
```

| Mode | Typical delay |
|---|---|
| HLS, 2 s segments, 2 s GOP | 2–4 s (the built-in player keeps 2 segments) |
| HLS, Safari or a TV (3 segments) | 6–8 s |
| LL-HLS, `part_duration` 0.2 | about 1 s |

## The player

`web/static/js/app.js` uses hls.js (`hls.light.min.js`, embedded) where
Media Source Extensions exist, and the browser's own HLS on older
iPhones.

```mermaid
stateDiagram-v2
    direction LR
    [*] --> connecting
    connecting --> live: video playing
    live --> connecting: picture frozen for 3 s
    connecting --> live: playing again
    connecting --> error: playlist error
    live --> error: fatal hls.js error
    error --> connecting: after 3 s or Retry now
```

- hls.js media errors are recovered in place; network errors show the
  server's message (the camera error) and retry every 3 s.
- `liveSyncDurationCount: 2` and `maxLiveSyncPlaybackRate: 1.1` keep
  playback near the live edge; with LL-HLS, hls.js' low-latency mode
  takes over.

## Timeouts

| What | Default | Where |
|---|---|---|
| session without requests → stop | 30 s | `server.Options.IdleTimeout` |
| camera sends nothing → end session | 30 s | `server.Options.NoPacketTimeout` |
| failed start answered from memory | 5 s | `failCache` |
| wait for the first codecs | 15 s | `session.feed` |
| blocking playlist / part request | 3 × target duration | vdk `format/hls` |
| on-demand camera idle → disconnect | 20 s | `relay.Options.IdleTimeout` |
| reconnect pause | 1 s | `relay.Options.RetryDelay` |
| player: retry after an error | 3 s | `app.js` |
