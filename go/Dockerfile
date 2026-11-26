# Build context is the repository root (see docker-compose.yml) so the SQL check files can be copied in.
FROM golang:1.26 AS build
WORKDIR /src/go
COPY go/go.mod go/go.sum ./
RUN go mod download
COPY go/ ./
RUN CGO_ENABLED=0 go build -o /out/ ./cmd/demo ./cmd/keys ./cmd/web
FROM gcr.io/distroless/static-debian12
COPY --from=build /out/demo /demo
COPY --from=build /out/keys /keys
COPY --from=build /out/web /web
COPY db/check /work/db/check
COPY db/demo /work/db/demo
COPY db/contract /work/db/contract
ENV DB_DIR=/work/db
ENTRYPOINT ["/demo"]
