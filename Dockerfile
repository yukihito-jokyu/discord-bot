# 常駐の bot（mihari）と巡回（patrol）の2つの実行ファイルを、1つのイメージに入れる。
# 起動するのは mihari。巡回の CronJob は command で patrol を選ぶ。

FROM golang:1.27.3-alpine@sha256:fa3d596898d9f126af7c01d14ee7597bab3f39cccf392ef36b69fe77cd681f18 AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mihari ./cmd/mihari \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/patrol ./cmd/patrol

# 証明書だけを持つ、シェルのない最小のイメージで動かす。
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=build /out/mihari /out/patrol /usr/local/bin/

USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/mihari"]
