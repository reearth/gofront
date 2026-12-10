# Builds the app into a distroless image, with Go as the only SDK:
#
#   docker build -t {{binary}} .
#   docker run --rm -p 8080:8080 {{binary}}
#
# The build context is the module: this folder, when init made its go.mod.
# The Go version of the first image must not be older than the go line of
# go.mod.
FROM golang:1.26 AS build
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache \
    go tool gofront install --frozen \
 && go generate ./... \
 && CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /out/app .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/app"]
