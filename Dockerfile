FROM golang:1.25 AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o storj-cosi-driver ./cmd/storj-cosi-driver

FROM gcr.io/distroless/static:nonroot

COPY --from=builder /build/storj-cosi-driver /usr/bin/storj-cosi-driver

VOLUME ["/var/lib/cosi"]

USER 65532:65532

ENTRYPOINT ["/usr/bin/storj-cosi-driver"]
