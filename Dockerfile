# Secret Santa. Go standard library only; static binary in an empty image: no shell, no package manager.
FROM docker.io/library/golang:1.27.5-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /santa .

FROM scratch
COPY --from=build /santa /santa
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s CMD ["/santa", "-healthcheck"]
ENTRYPOINT ["/santa"]
