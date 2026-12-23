# syntax=docker/dockerfile:1
FROM golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/aludel ./cmd/aludel \
  && install -d -m 0700 /out/data

FROM gcr.io/distroless/static-debian12:nonroot AS migrate
COPY --from=build /out/aludel /aludel
COPY --from=build --chown=nonroot:nonroot /out/data /data
WORKDIR /
VOLUME /data
ENTRYPOINT ["/aludel", "migrate"]
