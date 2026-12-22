# MAILAROO Marketing Site

Pure static HTML, CSS, and vanilla JavaScript marketing site for MAILAROO, packaged as a standalone non-root container meant to run on a separate domain from the MAILAROO application.

## Local Preview

```bash
python3 -m http.server 8081 --directory site
```

Then open `http://localhost:8081`.

## Build & Run Standalone Container

```bash
docker build -t mailaroo-site ./site
docker run --rm -p 8081:8080 mailaroo-site
```

The container runs `nginxinc/nginx-unprivileged:1.27-alpine` on port `8080`, exposes `/healthz` for reverse-proxy health checks, enables gzip compression, and sets strict security headers.
