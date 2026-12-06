@REM Cross-compile release binaries. The web UI is embedded, each binary is self-contained.
@SET CGO_ENABLED=0

@SET GOOS=windows
@SET GOARCH=amd64
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_amd64.exe

@SET GOOS=windows
@SET GOARCH=386
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_i386.exe

@SET GOOS=linux
@SET GOARCH=386
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_i386

@SET GOOS=linux
@SET GOARCH=amd64
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_amd64

@SET GOOS=linux
@SET GOARCH=arm
@SET GOARM=7
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_armv7

@SET GOOS=linux
@SET GOARCH=arm64
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_aarch64

@SET GOOS=darwin
@SET GOARCH=arm64
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_darwin_arm64

@SET GOOS=darwin
@SET GOARCH=amd64
go build -trimpath -ldflags "-s -w" -o bin/rtsp2hls_darwin
