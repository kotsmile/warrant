# The warrant backend: one static binary and the git client it shells out to.
#
# `warrant migrate` applies the goose migrations and exits — run it before the
# service (an initContainer in Kubernetes, a one-shot service in compose), so
# the schema is never behind the image reading it.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/warrant ./cmd/warrant

FROM alpine:3.20
# git is not a convenience here: warrant clones the managed repository and
# pushes approvals to it by shelling out to this binary (internal/lib/gitx).
# ca-certificates is what makes the HTTPS remote and the Keycloak calls work.
RUN apk add --no-cache git ca-certificates
# The clone is disposable state and the process is unprivileged, so the working
# copy lives in a directory this user owns.
RUN adduser -D -u 10001 warrant && mkdir -p /data/repo && chown warrant /data/repo
USER warrant
COPY --from=build /out/warrant /usr/local/bin/warrant
EXPOSE 8080
ENTRYPOINT ["warrant"]
CMD ["serve", "--config", "/etc/warrant/config.yml"]
