# Stage 1: Build
FROM golang:1.27-trixie AS builder

ARG TARGETARCH
ARG TAILWIND_VERSION=v4.3.5

WORKDIR /app

# Install Tailwind CSS standalone CLI matching target architecture
RUN arch="${TARGETARCH:-$(dpkg --print-architecture)}" && \
    case "${arch}" in \
      amd64) TW_ARCH="x64" ;; \
      arm64) TW_ARCH="arm64" ;; \
      *) echo "unsupported arch: ${arch}" && exit 1 ;; \
    esac && \
    curl -fsSL "https://github.com/tailwindlabs/tailwindcss/releases/download/${TAILWIND_VERSION}/tailwindcss-linux-${TW_ARCH}" \
      -o /usr/local/bin/tailwindcss && \
    chmod +x /usr/local/bin/tailwindcss

# Install dbmate
RUN go install github.com/amacneil/dbmate@latest

# Copy dependency files and install templ matching go.mod version
COPY go.mod go.sum ./
RUN go mod download && \
    TEMPL_VERSION=$(awk '$1 == "github.com/a-h/templ" { print $2 }' go.mod) && \
    go install "github.com/a-h/templ/cmd/templ@${TEMPL_VERSION}"

# Copy source code
COPY . .

# Generate Templ components and Tailwind CSS, then build
RUN go generate ./... && CGO_ENABLED=0 go build -o mailaroo ./cmd/mailaroo

# Create non-root user for runtime
RUN groupadd -r mailaroo && useradd -r -g mailaroo mailaroo

# Stage 2: Runtime
FROM gcr.io/distroless/base-debian13

COPY --from=builder /etc/ssl/certs /etc/ssl/certs
COPY --from=builder /etc/passwd /etc/passwd
COPY --from=builder /etc/group /etc/group

WORKDIR /app

# Copy binary and migrations (static assets are embedded in the binary)
COPY --from=builder --chown=mailaroo:mailaroo /app/mailaroo .
COPY --from=builder --chown=mailaroo:mailaroo /go/bin/dbmate /usr/local/bin/dbmate
COPY --from=builder --chown=mailaroo:mailaroo /app/db/migrations ./db/migrations

USER mailaroo

# SMTP (plain + submission + submissions) + Web UI
EXPOSE 25 465 587 8080

# The root command of the binary starts the server by default
ENTRYPOINT ["./mailaroo"]
