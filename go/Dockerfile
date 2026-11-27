# Build context is the repository root (see docker-compose.yml) so the SQL check files can be copied in.
FROM golang:1.26 AS build
WORKDIR /src/go
COPY go/go.mod go/go.sum ./
RUN go mod download
COPY go/ ./
RUN CGO_ENABLED=0 go build -o /out/ ./cmd/demo ./cmd/web ./cmd/userstore ./cmd/logcheck && mkdir /out/keys /out/archive
# The image is not built when a log call in the Go code unwraps a marked value (testdata is skipped).
RUN /out/logcheck /src/go
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/demo /demo
COPY --from=build /out/web /web
COPY --from=build /out/userstore /userstore
COPY --from=build /out/logcheck /logcheck
# A new volume takes its owner from this folder, so the program (not root) can make the key file in it.
COPY --from=build --chown=65532:65532 /out/keys /keys
# The same for the archive volume.
COPY --from=build --chown=65532:65532 /out/archive /archive
COPY db/check /work/db/check
COPY db/demo /work/db/demo
COPY db/gap-fixes /work/db/gap-fixes
ENV DB_DIR=/work/db
ENTRYPOINT ["/demo"]
