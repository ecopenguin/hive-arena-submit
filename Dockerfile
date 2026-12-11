# The ladder builds this from the repository root and runs it with no
# arguments: the agent reads ARENA_HOST, ARENA_GAME_ID and ARENA_NAME, plays
# one game and exits. Built from source (aggregate4); every dependency is
# in vendor/, so the build needs no network.
FROM golang:1.26 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=vendor -trimpath -buildvcs=false -ldflags="-s -w" -o /agent ./cmd/aggregate4

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /agent /agent
ENTRYPOINT ["/agent"]
