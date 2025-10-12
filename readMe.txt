Нужно установить эти пакеты
yt-dlp --version
ffmpeg -version

go build -ldflags="-H=windowsgui -s -w -extldflags=-static" .
https://github.com/yt-dlp/yt-dlp