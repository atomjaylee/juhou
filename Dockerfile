FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go view.go episodes.go refresh.go film_history.go digital_films.go episode_gaps.go health.go netflix_feed.go poster_cache.go prefs.go following.go search.go moviepilot.go emby.go config.go settings.go auth.go ./
COPY internal ./internal
COPY web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /juhou . && mkdir -p /config

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /juhou /juhou
COPY --from=build --chown=65532:65532 /config /config
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/juhou", "-addr", ":8080", "-db", "/config/juhou.db", "-config", "/config/config.json"]
