FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /gitscribe ./cmd/gitscribe

FROM alpine:3.23
RUN apk add --no-cache git ca-certificates
COPY --from=build /gitscribe /usr/local/bin/gitscribe
WORKDIR /repo
ENTRYPOINT ["gitscribe"]
