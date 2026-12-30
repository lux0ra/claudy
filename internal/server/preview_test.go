package server

import (
	"strings"
	"testing"

	"macshot-go/internal/db"
)

func TestBuildRichFileOGTagsVideoDiscordCompatibility(t *testing.T) {
	base := "https://cdn.example.com"
	view := base + "/abc123def456"
	direct := base + "/abc123def456.mp4"
	thumb := base + "/api/files/abc123def456/thumb"

	t.Run("small mp4 emits og:video without conflicting oembed or broken player card", func(t *testing.T) {
		tags := buildRichFileOGTags(base, view, direct, thumb, db.FileRecord{
			OriginalName: "clip.mp4",
			Kind:         "video",
			MIMEType:     "video/mp4",
			Size:         12 << 20,
		})
		for _, want := range []string{
			`<meta property="og:type" content="video.other" />`,
			`<meta property="og:video" content="` + direct + `" />`,
			`<meta property="og:video:secure_url" content="` + direct + `" />`,
			`<meta property="og:video:type" content="video/mp4" />`,
			`<meta property="og:video:width" content="1280" />`,
			`<meta property="og:video:height" content="720" />`,
		} {
			if !strings.Contains(tags, want) {
				t.Fatalf("missing %s in:\n%s", want, tags)
			}
		}
		if strings.Contains(tags, `application/json+oembed`) {
			t.Fatalf("small mp4 should not emit oembed link that overrides Discord video embed:\n%s", tags)
		}
		if strings.Contains(tags, `twitter:card" content="player"`) {
			t.Fatalf("small mp4 should not emit incomplete twitter:card=player:\n%s", tags)
		}
	})

	t.Run("oversized mp4 (>50 MiB) falls back to large thumbnail card", func(t *testing.T) {
		tags := buildRichFileOGTags(base, view, direct, thumb, db.FileRecord{
			OriginalName: "big.mp4",
			Kind:         "video",
			MIMEType:     "video/mp4",
			Size:         71 << 20,
			Width:        1920,
			Height:       1080,
		})
		if strings.Contains(tags, `og:video`) {
			t.Fatalf("oversized video should not emit og:video:\n%s", tags)
		}
		if !strings.Contains(tags, `<meta name="twitter:card" content="summary_large_image" />`) || !strings.Contains(tags, thumb) {
			t.Fatalf("oversized video should emit large thumbnail card:\n%s", tags)
		}
	})

	t.Run("quicktime mov falls back to large thumbnail card", func(t *testing.T) {
		tags := buildRichFileOGTags(base, view, base+"/abc123def456.mov", thumb, db.FileRecord{
			OriginalName: "screen.mov",
			Kind:         "video",
			MIMEType:     "video/quicktime",
			Size:         5 << 20,
		})
		if strings.Contains(tags, `og:video`) {
			t.Fatalf("mov should not emit og:video:\n%s", tags)
		}
		if !strings.Contains(tags, `<meta name="twitter:card" content="summary_large_image" />`) {
			t.Fatalf("mov should emit summary_large_image:\n%s", tags)
		}
	})
}
