# User guide

Everything needed to run RTSPtoHLS: install, configure, use the web UI,
play the streams in other players and fix common problems. How it works
inside is in [architecture.md](architecture.md), the endpoints in
[api.md](api.md).

- [Install](#install)
- [First run without a camera](#first-run-without-a-camera)
- [Camera URLs](#camera-urls)
- [Configuration recipes](#configuration-recipes)
- [The web UI](#the-web-ui)
- [Other players](#other-players)
- [Embedding a camera](#embedding-a-camera)
- [Running in production](#running-in-production)
- [Troubleshooting](#troubleshooting)

## Install

### Download

Archives for every release are on the
[Releases](https://github.com/deepch/RTSPtoHLS/releases/latest) page:

| Archive | For |
|---|---|
| `linux_amd64` | Linux on x86-64 PCs and servers |
| `linux_386` | Linux on 32-bit x86 |
| `linux_arm64` | Raspberry Pi 3/4/5 with a 64-bit OS, ARM servers, most ARM NAS and TV boxes |
| `linux_armv7` | Raspberry Pi 2/3/4 with a 32-bit OS, older ARM boards |
| `linux_armv6` | Raspberry Pi Zero and 1 |
| `linux_mips`, `linux_mipsle` | MIPS routers (OpenWrt); soft float, so no FPU is needed |
| `linux_mips64`, `linux_mips64le`, `linux_riscv64`, `linux_loong64`, `linux_ppc64le`, `linux_s390x` | other Linux CPUs |
| `windows_amd64`, `windows_386`, `windows_arm64` | Windows (`.zip`) |
| `darwin_arm64`, `darwin_amd64` | macOS on Apple silicon, on Intel |
| `freebsd_*`, `openbsd_*`, `netbsd_*` | the BSDs; `freebsd_amd64` also for pfSense and OPNsense |

Each archive holds the binary, a sample `config.json`, the README and the
license. Check a download against `SHA256SUMS`:

```bash
sha256sum -c SHA256SUMS --ignore-missing
```

macOS refuses to start an unsigned program downloaded from the internet;
clear the quarantine flag once:

```bash
xattr -d com.apple.quarantine ./rtsptohls
```

### From source

```bash
git clone https://github.com/deepch/RTSPtoHLS
cd RTSPtoHLS
make build
./rtsptohls -config config.json
```

The binary has the web UI inside and no dependencies; copy it anywhere.
`make dist` builds the release archives for every platform into `dist/`.

### Docker

```bash
docker run -d --name cams -p 8083:8083 \
  -v $PWD/config.json:/app/config.json ghcr.io/deepch/rtsptohls:1
```

Images: `linux/amd64`, `linux/arm64` and `linux/arm/v7`. Tags `latest`, `1`, `1.0`, `1.0.0` follow the
releases; pin a full version for reproducible deployments. To build the
image yourself: `make docker`.

Only the HTTP port is needed.

### Without a config file

```bash
./rtsptohls -listen :8083
```

starts with no cameras; paste an RTSP URL into the bar at the top of the
page to watch it.

## First run without a camera

[mediamtx](https://github.com/bluenviron/mediamtx) plus ffmpeg make a test
camera with sound:

```bash
./mediamtx &
ffmpeg -re -f lavfi -i testsrc2=size=1280x720:rate=25 -f lavfi -i sine=f=440 \
  -c:v libx264 -profile:v baseline -bf 0 -g 50 -pix_fmt yuv420p \
  -c:a aac -f rtsp rtsp://127.0.0.1:8554/test
```

```json
{
  "server": { "http_port": "127.0.0.1:8083" },
  "streams": { "test": { "url": "rtsp://127.0.0.1:8554/test" } }
}
```

Open <http://127.0.0.1:8083>, or play
`http://127.0.0.1:8083/stream/hls/test/index.m3u8` in VLC or Safari.

## Camera URLs

Credentials go into the URL. Percent-encode special characters in the
password: `@` → `%40`, `:` → `%3A`, `#` → `%23`, `/` → `%2F`.

| Vendor | Main stream | Sub stream |
|---|---|---|
| Hikvision, HiLook | `rtsp://user:pass@ip:554/Streaming/Channels/101` | `.../Channels/102` |
| Dahua, Amcrest, Lorex | `rtsp://user:pass@ip:554/cam/realmonitor?channel=1&subtype=0` | `subtype=1` |
| Reolink | `rtsp://user:pass@ip:554/h264Preview_01_main` | `h264Preview_01_sub` |
| Axis | `rtsp://user:pass@ip/axis-media/media.amp` | `?resolution=640x360` |
| TP-Link Tapo | `rtsp://user:pass@ip:554/stream1` | `stream2` |
| Uniview | `rtsp://user:pass@ip:554/media/video1` | `media/video2` |
| ONVIF cameras | ask the camera: ONVIF Device Manager shows the stream URI | |

`rtsps://` works too (TLS, port 322 by default). The certificate is
verified; for a camera with a self-signed certificate set
`"insecure_tls": true` on that stream.

## Configuration recipes

The full key reference is in the [README](../README.md#configuration).

### Several cameras

Each camera is one entry in `streams`; mind the commas between entries:

```json
{
  "server": { "http_port": ":8083" },
  "streams": {
    "front-door": { "url": "rtsp://admin:pass@192.168.1.10/Streaming/Channels/101" },
    "garage":     { "url": "rtsp://admin:pass@192.168.1.11/Streaming/Channels/102", "on_demand": true }
  }
}
```

Always-on (`front-door`) keeps the camera connected, so a new player gets
its first segment quickly. On-demand (`garage`) connects when the first
playlist is requested and disconnects about 50 s after the last request
(30 s session idle + 20 s camera idle).

### Lower latency (LL-HLS)

```json
"server": {
  "http_port": ":8083",
  "segment_duration": 1,
  "part_duration": 0.2
}
```

Parts of 0.2 s are published as soon as they are written, and players that
support Low-Latency HLS (hls.js, Safari, AVPlayer, ExoPlayer) play about
1 s behind the camera. Other players ignore the parts and play the
segments as usual. Set the camera's key frame interval to 1 s to match
the segment.

### Segment length

A segment can only start at a key frame, so `segment_duration` is a
minimum: with a camera that sends a key frame every 4 s, segments are 4 s
long whatever the setting. For short segments, lower the camera's
*I-frame interval* (or *GOP*) to 1–2 s and turn off "smart codec" /
H.264+ modes, which stretch it to many seconds.

`segments` (default 6) is how many segments the playlist lists. Players
start a few segments back from the end, so a longer playlist does not add
latency; it only lets slow clients catch up.

### Cameras that only offer RTP over UDP

The client asks for TCP and falls back to UDP when the camera answers
`461 Unsupported Transport`. To ask for UDP from the start, set
`"udp": true`.

### Cameras with G.711 audio

HLS in fMP4 carries AAC and Opus, not G.711 (PCMA/PCMU). Such audio is
dropped automatically and the video plays. Switch the camera's audio to
AAC to hear it, or set `"disable_audio": true`.

## The web UI

<p align="center">
  <img src="img/desktop-player.jpg" alt="Player with the camera list" width="100%">
</p>

**Player** (`/stream/player/{name}`, and `/` redirects to the first
camera). The camera list is on the left (a scrolling row on phones). The
badge shows `CONNECTING`, `LIVE` or `OFFLINE`; under the picture are the
resolution, the codecs, the bitrate and the latency. Hovering the picture
shows the buttons: sound, snapshot, picture-in-picture and fullscreen.
*Connection log* lists every step, including the playlist URL to copy
into another player.

The URL bar plays any RTSP URL without adding it to the config (press
`/` to focus it). Such streams are on-demand and forgotten when nobody
watches them.

<p align="center">
  <img src="img/desktop-grid.jpg" alt="All cameras on one page" width="100%">
</p>

**Grid** (`/grid`, the *All cameras* link). Every camera at once.
`/grid?streams=front-door,garage` shows only those.

<p align="center">
  <img src="img/mobile-player.jpg" alt="Player on a phone" width="32%">
  &nbsp;
  <img src="img/mobile-grid.jpg" alt="Grid on a phone" width="32%">
</p>

**Phones.** The layout collapses to one column. Android uses hls.js;
iPhones play HLS natively, on every iOS version.

<p align="center">
  <img src="img/desktop-error.jpg" alt="The player showing a camera error" width="100%">
</p>

**Errors** are shown in the player with the server's message (here: the
camera refused the connection). The player retries every 3 seconds;
*Retry now* skips the wait.

## Other players

The playlist is `http://server:8083/stream/hls/{name}/index.m3u8`.

| Player | How |
|---|---|
| VLC | *Media → Open Network Stream*, paste the playlist URL |
| ffplay / mpv | `mpv http://server:8083/stream/hls/front-door/index.m3u8` |
| Safari, iPhone, iPad, Apple TV | open the URL directly, or `<video src>` |
| Smart TVs, Android TV (ExoPlayer), Kodi | any "IPTV" or "network stream" app; an M3U list with one line per camera works |
| ffmpeg (recording) | `ffmpeg -i http://server:8083/stream/hls/front-door/index.m3u8 -c copy out.mp4` |

An M3U list for IPTV apps:

```
#EXTM3U
#EXTINF:-1,Front door
http://192.168.1.20:8083/stream/hls/front-door/index.m3u8
#EXTINF:-1,Garage
http://192.168.1.20:8083/stream/hls/garage/index.m3u8
```

## Embedding a camera

### An iframe

The bare player, without header, list and log:

```html
<iframe src="http://192.168.1.20:8083/stream/player/front-door?embed=1"
        style="width: 640px; aspect-ratio: 16 / 9; border: 0"
        allow="autoplay; fullscreen; picture-in-picture"></iframe>
```

### Your own page

[api.md](api.md) has an hls.js example. Serve the page from another origin
by listing that origin in `cross_origin_domains`.

### Home Assistant

A *Webpage* card with the iframe URL, or the *Generic camera* integration
with the playlist URL as the stream source.

## Running in production

### systemd

```ini
# /etc/systemd/system/rtsptohls.service
[Unit]
Description=RTSPtoHLS
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/rtsptohls -config /etc/rtsptohls/config.json
Restart=always
RestartSec=2
DynamicUser=yes
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now rtsptohls
sudo systemctl stop rtsptohls
journalctl -u rtsptohls -f
```

The server shuts down cleanly on `SIGINT`/`SIGTERM` (Ctrl+C in a
terminal). To change the camera list, edit the config and restart;
players reload by themselves.

### Behind a reverse proxy

RTSPtoHLS has no user accounts and no TLS of its own. To publish it, put
it behind a proxy that adds HTTPS and authentication, and keep
`http_port` on localhost. Turn off buffering so that blocking LL-HLS
requests and segments are passed on as soon as they are ready:

```nginx
server {
    listen 443 ssl;
    server_name cams.example.com;
    ssl_certificate     /etc/letsencrypt/live/cams.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/cams.example.com/privkey.pem;

    auth_basic           "Cameras";
    auth_basic_user_file /etc/nginx/cams.htpasswd;

    location / {
        proxy_pass http://127.0.0.1:8083;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_buffering off;
    }
}
```

Caddy:

```
cams.example.com {
    basicauth { admin <bcrypt-hash> }
    reverse_proxy 127.0.0.1:8083
}
```

Players that cannot send a password (TVs, some IPTV apps) need the proxy
to allow the `/stream/hls/` path by IP or a secret path prefix instead.

`/stream/url` connects to any URL a client sends. Behind a proxy with
authentication that is fine; never expose it on an untrusted network
without one.

## Troubleshooting

Open *Connection log* under the player first: it shows which step
failed. Set `"debug": true` on a stream to log the RTSP dialogue.

| Symptom | Cause | Fix |
|---|---|---|
| *dial tcp ... connection refused* | wrong IP or port, camera off | check the URL with `ffprobe rtsp://...` from the server |
| ... `401 Unauthorized` | wrong credentials or unencoded special characters | percent-encode the password |
| 415, *no supported video* | no H.264/H.265 video, e.g. MJPEG | switch the camera to H.264 |
| H.265 stream: black or *can't play* | the browser has no H.265 decoder (Firefox, Chrome without hardware support) | use H.264 (the camera's sub stream often is), or Safari/Edge |
| segments much longer than `segment_duration` | the camera's key frame interval is longer | set the I-frame interval to 1–2 s, turn off smart codec |
| delay of 6–10 s | long segments; or the player keeps 3 segments (Safari, TVs) | shorter segments, or `part_duration` (LL-HLS) |
| no sound | the video starts muted; or the camera sends G.711 | click the speaker button; set the camera's audio to AAC |
| long wait before the first picture | on-demand stream: the camera has to connect and send a key frame, then a segment has to fill | `on_demand: false` |
| LL-HLS stalls behind a proxy | the proxy buffers responses | `proxy_buffering off` |
| `461 Unsupported Transport` in the debug log | the camera only offers RTP over UDP | handled automatically; the camera must reach the server's UDP ports |
