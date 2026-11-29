# The ladder builds this from the repository root and runs it with no
# arguments: the agent reads ARENA_HOST, ARENA_GAME_ID and ARENA_NAME, plays
# one game and exits. `agent` is a prebuilt static linux/amd64 binary.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --chmod=755 agent /agent
ENTRYPOINT ["/agent"]
