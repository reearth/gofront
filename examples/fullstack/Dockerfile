# Builds the example into a distroless image, with Go as the only SDK.
#
# The example uses the gofront of this repository (the replace line in
# go.mod), so the build context is the repository root:
#
#   docker build -f examples/fullstack/Dockerfile -t fullstack .
#   docker run --rm -p 8080:8080 fullstack
#
# In a project of your own, without the replace line, the context is the
# project itself and the second WORKDIR goes away.
FROM golang:1.26 AS build
WORKDIR /src
COPY . .
WORKDIR /src/examples/fullstack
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
