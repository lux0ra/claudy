package server

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	"macshot-go/internal/db"
	"macshot-go/internal/ratelimit"
	"macshot-go/internal/storage"
)

// formatDurationHuman formats milliseconds into M:SS or H:MM:SS for social preview cards.
func formatDurationHuman(ms int64) string {
	if ms <= 0 {
		return ""
	}
	totalSec := ms / 1000
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func buildFileOGDescription(rec db.FileRecord) string {
	parts := []string{formatBytes(rec.Size)}
	if rec.Width > 0 && rec.Height > 0 {
		parts = append(parts, fmt.Sprintf("%d×%d", rec.Width, rec.Height))
	}
	if d := formatDurationHuman(rec.DurationMs); d != "" {
		parts = append(parts, d)
	}
	if rec.ArchiveEntries > 0 {
		parts = append(parts, fmt.Sprintf("%d files", rec.ArchiveEntries))
	}
	if rec.MIMEType != "" {
		parts = append(parts, rec.MIMEType)
	}
	return strings.Join(parts, " · ")
}

// Discord Media Proxy refuses to proxy external videos larger than ~50 MiB and only embeds mp4/webm.
const discordMaxDirectVideoBytes = 50 << 20

func isEmbeddableDirectVideo(rec db.FileRecord) bool {
	if rec.MIMEType != "video/mp4" && rec.MIMEType != "video/webm" {
		return false
	}
	return rec.Size <= 0 || rec.Size <= discordMaxDirectVideoBytes
}

// buildRichFileOGTags builds Open Graph, Twitter Card, and oEmbed discovery tags for
// Telegram, Discord, and iMessage. Callers MUST verify the file is public and unlocked.
func buildRichFileOGTags(baseURL, viewURL, directURL, thumbURL string, rec db.FileRecord) string {
	var b strings.Builder
	title := html.EscapeString(rec.OriginalName)
	desc := html.EscapeString(buildFileOGDescription(rec))
	escView := html.EscapeString(viewURL)
	escDirect := html.EscapeString(directURL)
	emitOEmbed := true

	b.WriteString(`<meta property="og:site_name" content="Claudy" />` + "\n")
	b.WriteString(fmt.Sprintf(`<meta property="og:title" content="%s" />`+"\n", title))
	b.WriteString(fmt.Sprintf(`<meta property="og:description" content="%s" />`+"\n", desc))
	b.WriteString(fmt.Sprintf(`<meta property="og:url" content="%s" />`+"\n", escView))
	b.WriteString(fmt.Sprintf(`<meta name="twitter:title" content="%s" />`+"\n", title))
	b.WriteString(fmt.Sprintf(`<meta name="twitter:description" content="%s" />`+"\n", desc))

	switch rec.Kind {
	case "image":
		b.WriteString(`<meta property="og:type" content="website" />` + "\n")
		// Do not point social unfurlers at dangerous inline image types (e.g. SVG served as attachment).
		if !storage.IsDangerousInline(rec.MIMEType, rec.Ext) {
			b.WriteString(fmt.Sprintf(`<meta property="og:image" content="%s" />`+"\n", escDirect))
			if rec.MIMEType != "" {
				b.WriteString(fmt.Sprintf(`<meta property="og:image:type" content="%s" />`+"\n", html.EscapeString(rec.MIMEType)))
			}
			if rec.Width > 0 && rec.Height > 0 {
				b.WriteString(fmt.Sprintf(`<meta property="og:image:width" content="%d" />`+"\n", rec.Width))
				b.WriteString(fmt.Sprintf(`<meta property="og:image:height" content="%d" />`+"\n", rec.Height))
			}
			b.WriteString(`<meta name="twitter:card" content="summary_large_image" />` + "\n")
			b.WriteString(fmt.Sprintf(`<meta name="twitter:image" content="%s" />`+"\n", escDirect))
		} else {
			b.WriteString(`<meta name="twitter:card" content="summary" />` + "\n")
		}

	case "video":
		if isEmbeddableDirectVideo(rec) {
			// Skip oEmbed type="link" so Discord renders the native og:video player instead of downgrading to a link card.
			emitOEmbed = false
			b.WriteString(`<meta property="og:type" content="video.other" />` + "\n")
			b.WriteString(fmt.Sprintf(`<meta property="og:video" content="%s" />`+"\n", escDirect))
			if strings.HasPrefix(directURL, "https://") {
				b.WriteString(fmt.Sprintf(`<meta property="og:video:secure_url" content="%s" />`+"\n", escDirect))
			}
			b.WriteString(fmt.Sprintf(`<meta property="og:video:type" content="%s" />`+"\n", html.EscapeString(rec.MIMEType)))
			w, h := rec.Width, rec.Height
			if w <= 0 || h <= 0 {
				w, h = 1280, 720
			}
			b.WriteString(fmt.Sprintf(`<meta property="og:video:width" content="%d" />`+"\n", w))
			b.WriteString(fmt.Sprintf(`<meta property="og:video:height" content="%d" />`+"\n", h))
			if thumbURL != "" {
				escThumb := html.EscapeString(thumbURL)
				b.WriteString(fmt.Sprintf(`<meta property="og:image" content="%s" />`+"\n", escThumb))
				b.WriteString(fmt.Sprintf(`<meta name="twitter:image" content="%s" />`+"\n", escThumb))
			}
		} else {
			// Large (>50 MiB) or non-mp4/webm videos fall back to a large thumbnail card so Discord still shows a rich preview.
			b.WriteString(`<meta property="og:type" content="website" />` + "\n")
			if thumbURL != "" {
				escThumb := html.EscapeString(thumbURL)
				b.WriteString(fmt.Sprintf(`<meta property="og:image" content="%s" />`+"\n", escThumb))
				b.WriteString(`<meta name="twitter:card" content="summary_large_image" />` + "\n")
				b.WriteString(fmt.Sprintf(`<meta name="twitter:image" content="%s" />`+"\n", escThumb))
			} else {
				b.WriteString(`<meta name="twitter:card" content="summary" />` + "\n")
			}
		}

	case "audio":
		b.WriteString(`<meta property="og:type" content="music.song" />` + "\n")
		b.WriteString(fmt.Sprintf(`<meta property="og:audio" content="%s" />`+"\n", escDirect))
		if rec.MIMEType != "" {
			b.WriteString(fmt.Sprintf(`<meta property="og:audio:type" content="%s" />`+"\n", html.EscapeString(rec.MIMEType)))
		}
		b.WriteString(`<meta name="twitter:card" content="summary" />` + "\n")

	default:
		b.WriteString(`<meta property="og:type" content="website" />` + "\n")
		if thumbURL != "" {
			escThumb := html.EscapeString(thumbURL)
			b.WriteString(fmt.Sprintf(`<meta property="og:image" content="%s" />`+"\n", escThumb))
			b.WriteString(`<meta name="twitter:card" content="summary_large_image" />` + "\n")
			b.WriteString(fmt.Sprintf(`<meta name="twitter:image" content="%s" />`+"\n", escThumb))
		} else {
			b.WriteString(`<meta name="twitter:card" content="summary" />` + "\n")
		}
	}

	if baseURL != "" && emitOEmbed {
		oembedURL := baseURL + "/api/oembed?url=" + url.QueryEscape(viewURL)
		b.WriteString(fmt.Sprintf(`<link rel="alternate" type="application/json+oembed" href="%s" title="%s" />`+"\n", html.EscapeString(oembedURL), title))
	}
	return b.String()
}

// GET /api/oembed?url=... — oEmbed 1.0 endpoint for rich Discord / Telegram / iMessage cards.
// Strictly refuses private, deleted, password-protected, or one-time links.
func (s *Server) handleOEmbed(w http.ResponseWriter, r *http.Request) {
	ip := ratelimit.ClientIP(r, s.cfg.TrustProxyHeaders)
	if !s.generalLimit.Allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "Rate limit exceeded")
		return
	}
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL == "" {
		jsonError(w, http.StatusBadRequest, "url parameter is required")
		return
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid url")
		return
	}
	base := s.configSnapshot().BaseURL
	if baseU, err := url.Parse(base); err == nil && baseU.Host != "" && !strings.EqualFold(u.Host, baseU.Host) {
		jsonError(w, http.StatusNotFound, "not found")
		return
	}

	clean := strings.Trim(u.Path, "/")
	if clean == "" {
		jsonError(w, http.StatusNotFound, "not found")
		return
	}

	serveShareOEmbed := func(shareKey string) bool {
		if shareKey == "" || strings.Contains(shareKey, "/") {
			return false
		}
		link, status, _ := s.resolveActiveShare(r.Context(), shareKey)
		// Never expose metadata or direct download URLs for password-protected or download-limited shares.
		if status != http.StatusOK || link.HasPassword || link.MaxDownloads > 0 {
			return false
		}
		if link.TargetType == db.ShareTargetFile {
			rec, err := s.db.GetByID(r.Context(), link.TargetID)
			if err != nil || rec.DeletedAt != nil {
				return false
			}
			if rec.Kind == "image" && (rec.Width <= 0 || rec.Height <= 0) {
				s.lazyBackfillMeta(r.Context(), &rec)
			}
			directURL := base + "/api/shares/" + shareKey + "/download"
			thumbURL := ""
			if rec.ThumbPath != "" {
				thumbURL = base + "/api/shares/" + shareKey + "/thumb"
			}
			s.writeOEmbedFile(w, base, directURL, thumbURL, rec, true)
			return true
		}
		if link.TargetType == db.ShareTargetFolder {
			fl, err := s.db.GetActiveFolder(r.Context(), link.TargetID)
			if err != nil {
				return false
			}
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			jsonReply(w, http.StatusOK, map[string]any{
				"version":       "1.0",
				"type":          "link",
				"provider_name": "Claudy",
				"provider_url":  base,
				"title":         fl.Name,
				"author_name":   "Shared folder on Claudy",
			})
			return true
		}
		return false
	}

	// Case 1: explicit /s/{key}
	if strings.HasPrefix(clean, "s/") {
		if !serveShareOEmbed(strings.TrimPrefix(clean, "s/")) {
			jsonError(w, http.StatusNotFound, "not found")
		}
		return
	}

	// Case 2: /{id} or /v/{id} (with fallback to custom share slug if 12-char slug looks like a file ID)
	id := clean
	explicitFileRoute := false
	if strings.HasPrefix(clean, "v/") {
		id = strings.TrimPrefix(clean, "v/")
		explicitFileRoute = true
	}
	if !strings.Contains(id, "/") && storage.IsValidAnyID(id) {
		if rec, err := s.lookupFileByID(r.Context(), id); err == nil {
			// Never expose private or restricted files in oEmbed.
			priv, err := s.db.IsFileEffectivelyPrivate(r.Context(), rec)
			if err != nil || priv {
				jsonError(w, http.StatusNotFound, "not found")
				return
			}
			if rec.Kind == "image" && (rec.Width <= 0 || rec.Height <= 0) {
				s.lazyBackfillMeta(r.Context(), &rec)
			}
			directURL := s.shortDirectURL(rec)
			thumbURL := ""
			if rec.ThumbPath != "" {
				thumbURL = base + "/api/files/" + rec.ID + "/thumb"
			}
			s.writeOEmbedFile(w, base, directURL, thumbURL, rec, false)
			return
		}
	}

	// Case 3: custom root share slug (including 12-char alphanumeric slugs not matching any file ID)
	if !explicitFileRoute && !strings.Contains(clean, "/") && serveShareOEmbed(clean) {
		return
	}
	jsonError(w, http.StatusNotFound, "not found")
}

func (s *Server) writeOEmbedFile(w http.ResponseWriter, base, directURL, thumbURL string, rec db.FileRecord, isShare bool) {
	if isShare {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	resp := map[string]any{
		"version":       "1.0",
		"provider_name": "Claudy",
		"provider_url":  base,
		"title":         rec.OriginalName,
		"author_name":   buildFileOGDescription(rec),
	}
	// oEmbed 1.0 requires width & height for type="photo"; fall back to "link" when dimensions are unavailable or unsafe inline.
	if rec.Kind == "image" && !storage.IsDangerousInline(rec.MIMEType, rec.Ext) && rec.Width > 0 && rec.Height > 0 {
		resp["type"] = "photo"
		resp["url"] = directURL
		resp["width"] = rec.Width
		resp["height"] = rec.Height
	} else {
		resp["type"] = "link"
	}
	if thumbURL != "" {
		resp["thumbnail_url"] = thumbURL
	}
	jsonReply(w, http.StatusOK, resp)
}
