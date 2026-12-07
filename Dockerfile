# Demo UI for hosting. Simulated mode needs no configuration.
# Live mode: set RPC_URL, PAYER_PRIVATE_KEY, SELLER_PAY_TO and either
# LIVE_PASSCODE or LIVE_OPEN=true (anyone may pay) as the host's secret env
# vars (optional LIVE_DAILY_CAP, default 20 paid runs a day, none for no cap). That
# offers the public x402.org facilitator; FACILITATOR_PRIVATE_KEY adds our
# own. ALLOWED_ORIGINS lets a separately hosted page (Vercel) call the API.
# Never bake keys into the image.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party ./third_party
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ui ./cmd/ui

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ui /ui
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/ui", "-public", "-env", "/nonexistent"]
