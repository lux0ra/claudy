package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"syscall"

	"macshot-go/internal/config"
	"macshot-go/internal/storage"
)

// StorageRuleCategories defines the fixed set of categories supported by Storage Rules.
var StorageRuleCategories = []string{
	"image",
	"video",
	"audio",
	"document",
	"archive",
	"code",
	"other",
}

// StorageRules controls deterministic hybrid routing and safe space-only fallback.
type StorageRules struct {
	Categories      map[string]string `json:"categories"`        // category -> "default"|"local"|"oci"
	SizeThresholdMB int64             `json:"size_threshold_mb"` // 0 = disabled
	SizeTarget      string            `json:"size_target"`       // "default"|"local"|"oci"
	FallbackEnabled bool              `json:"fallback_enabled"`  // default false; space errors only
}

func defaultStorageRules() StorageRules {
	cats := make(map[string]string, len(StorageRuleCategories))
	for _, c := range StorageRuleCategories {
		cats[c] = "default"
	}
	return StorageRules{
		Categories:      cats,
		SizeThresholdMB: 0,
		SizeTarget:      "default",
		FallbackEnabled: false,
	}
}

func parseStorageRules(raw string) StorageRules {
	r := defaultStorageRules()
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return r
	}
	var parsed StorageRules
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return r
	}
	r.SizeThresholdMB = max(0, parsed.SizeThresholdMB)
	r.SizeTarget = normalizeRuleTarget(parsed.SizeTarget)
	r.FallbackEnabled = parsed.FallbackEnabled
	for _, c := range StorageRuleCategories {
		if v, ok := parsed.Categories[c]; ok {
			r.Categories[c] = normalizeRuleTarget(v)
		}
	}
	return r
}

func normalizeStorageRules(in StorageRules) StorageRules {
	r := defaultStorageRules()
	r.SizeThresholdMB = max(0, in.SizeThresholdMB)
	if r.SizeThresholdMB > 1<<20 { // sanity cap: 1 TiB in MB
		r.SizeThresholdMB = 1 << 20
	}
	r.SizeTarget = normalizeRuleTarget(in.SizeTarget)
	r.FallbackEnabled = in.FallbackEnabled
	for _, c := range StorageRuleCategories {
		if v, ok := in.Categories[c]; ok {
			r.Categories[c] = normalizeRuleTarget(v)
		}
	}
	return r
}

func normalizeRuleTarget(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case storage.TypeLocal:
		return storage.TypeLocal
	case storage.TypeOCI, "object":
		return storage.TypeOCI
	default:
		return "default"
	}
}

func (s *Server) currentStorageRules() StorageRules {
	s.cfgMu.RLock()
	raw := s.cfg.StorageRulesJSON
	s.cfgMu.RUnlock()
	return parseStorageRules(raw)
}

func classifyStorageCategory(detected storage.DetectedFormat) string {
	if detected.IsImage || detected.Kind == "image" {
		return "image"
	}
	if detected.IsVideo || detected.Kind == "video" {
		return "video"
	}
	switch detected.Kind {
	case "audio":
		return "audio"
	case "pdf":
		return "document"
	case "archive":
		return "archive"
	case "code", "text", "note":
		return "code"
	}
	switch strings.ToLower(strings.TrimPrefix(detected.Ext, ".")) {
	case "doc", "docx", "xls", "xlsx", "ppt", "pptx", "odt", "ods", "odp", "rtf", "epub", "csv", "pdf":
		return "document"
	case "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar", "zst":
		return "archive"
	case "md", "markdown", "txt", "json", "yaml", "yml", "xml", "toml", "ini", "go", "js", "ts", "py", "rs", "c", "cpp", "h", "java", "sh", "sql", "html", "css", "svelte":
		return "code"
	default:
		return "other"
	}
}

// resolveUseLocalWithRules applies the deterministic priority:
// 1. Explicit upload target override
// 2. Size threshold rule
// 3. Category rule
// 4. Legacy routing rules / global default (images -> OCI, rest -> local)
func (s *Server) resolveUseLocalWithRules(detected storage.DetectedFormat, size int64, override string) bool {
	s.cfgMu.RLock()
	mode := s.cfg.StorageMode
	hasOCI := s.getObject() != nil
	rImg, rVid, rFiles := s.cfg.RoutingImages, s.cfg.RoutingVideos, s.cfg.RoutingFiles
	rules := parseStorageRules(s.cfg.StorageRulesJSON)
	s.cfgMu.RUnlock()

	if !hasOCI || mode == config.ModeLocal {
		return true
	}
	if mode == config.ModeObject {
		return false
	}

	// 1. Explicit upload target
	switch strings.ToLower(strings.TrimSpace(override)) {
	case storage.TypeLocal:
		return true
	case storage.TypeOCI, "object":
		return false
	}

	// 2. Size rule
	if rules.SizeThresholdMB > 0 && size > rules.SizeThresholdMB<<20 {
		switch rules.SizeTarget {
		case storage.TypeLocal:
			return true
		case storage.TypeOCI:
			return false
		}
	}

	// 3. Category rule
	cat := classifyStorageCategory(detected)
	switch rules.Categories[cat] {
	case storage.TypeLocal:
		return true
	case storage.TypeOCI:
		return false
	}

	// 4. Legacy per-type routing / global default
	rule := rFiles
	if detected.IsImage {
		rule = rImg
	} else if detected.IsVideo {
		rule = rVid
	}
	if rule == storage.TypeLocal {
		return true
	}
	if rule == storage.TypeOCI {
		return false
	}
	return !detected.IsImage
}

// isInsufficientSpaceErr returns true ONLY for clear insufficient-space conditions.
// Auth, integrity, permission, network, or ambiguous write errors must NEVER trigger fallback.
func isInsufficientSpaceErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, storage.ErrInsufficientSpace) || errors.Is(err, syscall.ENOSPC) {
		return true
	}
	return false
}

// jsonErrorCode writes a JSON error response with an explicit, stable machine error code.
func jsonErrorCode(w http.ResponseWriter, status int, code, msg string) {
	jsonReply(w, status, map[string]string{
		"error": msg,
		"code":  code,
	})
}

func localFreeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
