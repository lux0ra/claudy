package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"sort"
	"strings"
)

const (
	settingBlockedExtensions = "policy_blocked_extensions"
	settingStripEXIF         = "policy_strip_exif"
)

// DefaultDangerousExtensions is offered as a one-click preset in Settings -> Policies.
var DefaultDangerousExtensions = []string{
	"apk", "appimage", "bat", "cmd", "com", "deb", "dmg", "exe",
	"jse", "msi", "pif", "pkg", "ps1", "rpm", "scr", "sh", "vbe", "vbs", "wsf",
}

type uploadPolicy struct {
	BlockedExtensions []string `json:"blocked_extensions"`
	StripEXIF         bool     `json:"strip_exif"`
}

func normalizeExtensions(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		for _, part := range strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || r == ' ' || r == ';' || r == '\n' || r == '\t'
		}) {
			ext := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(part, ".")))
			if ext == "" || len(ext) > 16 {
				continue
			}
			valid := true
			for i := 0; i < len(ext); i++ {
				c := ext[i]
				if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
					valid = false
					break
				}
			}
			if !valid {
				continue
			}
			if _, ok := seen[ext]; ok {
				continue
			}
			seen[ext] = struct{}{}
			out = append(out, ext)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) getUploadPolicy(ctx context.Context) uploadPolicy {
	p := uploadPolicy{BlockedExtensions: []string{}}
	if s.db == nil {
		return p
	}
	if raw, ok, err := s.db.GetSetting(ctx, settingBlockedExtensions); err == nil && ok && strings.TrimSpace(raw) != "" {
		var list []string
		if json.Unmarshal([]byte(raw), &list) == nil {
			p.BlockedExtensions = normalizeExtensions(list)
		} else {
			p.BlockedExtensions = normalizeExtensions([]string{raw})
		}
	}
	if raw, ok, err := s.db.GetSetting(ctx, settingStripEXIF); err == nil && ok {
		p.StripEXIF = raw == "1" || strings.EqualFold(raw, "true")
	}
	return p
}

// blockedExtensionFor returns the matching blocked extension (if any) for either the
// user-supplied filename extension or the content-detected extension.
func (s *Server) blockedExtensionFor(ctx context.Context, filename, detectedExt string) string {
	pol := s.getUploadPolicy(ctx)
	if len(pol.BlockedExtensions) == 0 {
		return ""
	}
	blocked := make(map[string]struct{}, len(pol.BlockedExtensions))
	for _, ext := range pol.BlockedExtensions {
		blocked[ext] = struct{}{}
	}
	check := func(ext string) string {
		e := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(ext, ".")))
		if e == "" {
			return ""
		}
		if _, hit := blocked[e]; hit {
			return e
		}
		return ""
	}
	if hit := check(path.Ext(strings.TrimSpace(filename))); hit != "" {
		return hit
	}
	return check(detectedExt)
}

// GET /api/admin/policies/upload
func (s *Server) handleGetUploadPolicy(w http.ResponseWriter, r *http.Request) {
	pol := s.getUploadPolicy(r.Context())
	jsonReply(w, http.StatusOK, map[string]any{
		"blocked_extensions": pol.BlockedExtensions,
		"strip_exif":         pol.StripEXIF,
		"dangerous_preset":   DefaultDangerousExtensions,
	})
}

// PATCH /api/admin/policies/upload (admin + CSRF)
func (s *Server) handleUpdateUploadPolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var body struct {
		BlockedExtensions *[]string `json:"blocked_extensions"`
		StripEXIF         *bool     `json:"strip_exif"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if body.BlockedExtensions != nil {
		clean := normalizeExtensions(*body.BlockedExtensions)
		if len(clean) > 100 {
			jsonError(w, http.StatusBadRequest, "Too many blocked extensions (max 100)")
			return
		}
		encoded, _ := json.Marshal(clean)
		if err := s.db.SetSetting(r.Context(), settingBlockedExtensions, string(encoded)); err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to save upload policy")
			return
		}
	}
	if body.StripEXIF != nil {
		val := "0"
		if *body.StripEXIF {
			val = "1"
		}
		if err := s.db.SetSetting(r.Context(), settingStripEXIF, val); err != nil {
			jsonError(w, http.StatusInternalServerError, "Failed to save upload policy")
			return
		}
	}
	s.handleGetUploadPolicy(w, r)
}
