# Build stage
# Fest auf Version und Digest: ein schwimmender Tag liefert je nach Zeitpunkt
# eine andere Toolchain. Beim Heben der go-Zeile in go.mod hier mitziehen
# (`crane digest golang:<version>-alpine`).
FROM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS builder

# Das offizielle golang-Image setzt GOTOOLCHAIN=local und laedt deshalb NIE
# eine Toolchain nach: verlangt go.mod mehr, als das Image mitbringt, bricht
# `go mod download` ab mit "go.mod requires go >= X (running go Y;
# GOTOOLCHAIN=local)". Genau das ist beim Heben auf 1.26.10 passiert, solange
# `golang:1.26-alpine` lokal noch auf 1.26.9 stand.
#
# `auto` bleibt als Absicherung, falls go.mod dem Image vorauslaeuft: so
# deckt die go-Zeile in go.mod weiter alle drei Bauwege ab - CI, lokaler Bau,
# Container -, so wie es der Kommentar dort beschreibt. Kostet nichts, wenn
# das Image passt: dann laedt `auto` nichts nach.
ENV GOTOOLCHAIN=auto

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /broker .

# Runtime stage
# Ebenfalls fest auf den Digest: `:nonroot` wird laufend neu gebaut, ohne
# Digest waere das ausgelieferte Image nicht reproduzierbar. Der Digest ist der
# des Multi-Arch-Index (amd64, arm64, ...), nicht einer einzelnen Plattform.
# Angehoben wird per Dependabot (.github/dependabot.yml); von Hand:
# `crane digest gcr.io/distroless/static-debian12:nonroot`.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=builder /broker /broker

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/broker"]
