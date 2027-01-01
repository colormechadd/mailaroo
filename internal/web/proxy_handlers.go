package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/internal/netutil"
	"github.com/colormechadd/mailaroo/internal/proxy"
)

func isPrivateIP(ip net.IP) bool {
	return netutil.IsPrivateOrReservedIP(ip)
}

// ssrfSafeDialContext resolves the target hostname and rejects connections to
// private/loopback IP ranges before dialing. This check runs after DNS
// resolution so it catches DNS-based SSRF attempts.
func ssrfSafeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return netutil.SafeDialContext(ctx, network, addr)
}

// allowedProxyImageTypes enumerates safe raster image media types that
// /proxy/image may serve. Active formats such as image/svg+xml are excluded.
var allowedProxyImageTypes = map[string]string{
	"image/png":                "image/png",
	"image/jpeg":               "image/jpeg",
	"image/jpg":                "image/jpeg",
	"image/gif":                "image/gif",
	"image/webp":               "image/webp",
	"image/avif":               "image/avif",
	"image/bmp":                "image/bmp",
	"image/x-icon":             "image/x-icon",
	"image/vnd.microsoft.icon": "image/x-icon",
}

func isAVIFMagic(b []byte) bool {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return false
	}
	brand := string(b[8:12])
	return brand == "avif" || brand == "avis" || bytes.Contains(b[:min(len(b), 32)], []byte("avif"))
}

var proxyHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		DialContext: ssrfSafeDialContext,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("proxy: too many redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return fmt.Errorf("proxy: disallowed redirect scheme %q", req.URL.Scheme)
		}
		return nil
	},
}

// handleProxyImage fetches an externally-hosted image server-side and streams
// it to the client, preventing the sender from learning the reader's IP.
// The URL is HMAC-signed to prevent open-redirect and SSRF abuse.
func (s *Server) handleProxyImage(w http.ResponseWriter, r *http.Request) {
	rawURLBytes, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("url"))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	rawURL := string(rawURLBytes)
	sig := r.URL.Query().Get("sig")

	if !proxy.VerifyURL(s.proxyKey, rawURL, sig) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Mailaroo-ImageProxy/1.0)")
	req.Header.Set("Via", "1.1 mailaroo-image-proxy")
	if v := r.Header.Get("If-None-Match"); v != "" {
		req.Header.Set("If-None-Match", v)
	}
	if v := r.Header.Get("If-Modified-Since"); v != "" {
		req.Header.Set("If-Modified-Since", v)
	}
	resp, err := proxyHTTPClient.Do(req)
	if err != nil {
		s.logger.Error("image proxy fetch failed", "url", rawURL, "err", err)
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	ct := resp.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	canonicalCT, ok := allowedProxyImageTypes[strings.ToLower(mediaType)]
	if !ok {
		s.logger.Error("image proxy received disallowed content type", "url", rawURL, "content_type", ct)
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}

	limited := io.LimitReader(resp.Body, 10<<20)
	var sniffBuf [512]byte
	n, readErr := io.ReadFull(limited, sniffBuf[:])
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		s.logger.Error("image proxy read failed", "url", rawURL, "err", readErr)
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	}
	head := sniffBuf[:n]
	sniffedCT, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	if canonicalSniffed, ok := allowedProxyImageTypes[strings.ToLower(sniffedCT)]; ok {
		canonicalCT = canonicalSniffed
	} else if canonicalCT == "image/avif" && isAVIFMagic(head) {
		// http.DetectContentType does not recognize AVIF; magic bytes verified.
	} else {
		s.logger.Error("image proxy sniffed disallowed content type", "url", rawURL, "declared", ct, "sniffed", sniffedCT)
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}

	w.Header().Set("Content-Type", canonicalCT)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	for _, h := range []string{"ETag", "Last-Modified"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if _, err := w.Write(head); err != nil {
		return
	}
	_, _ = io.Copy(w, limited)
}
