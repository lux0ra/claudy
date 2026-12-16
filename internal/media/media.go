package media

import (
	"context"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

const (
	maxDecodePixels = 25_000_000 // Guard against decompression bombs (25 MP max for thumbnails)
	maxThumbWidth   = 480
)

type Job struct {
	FileID      string
	StorageType string
	Bucket      string
	Filename    string
	Kind        string // "image" or "video"
}

type Processor struct {
	queue      chan Job
	db         *db.DB
	local      *storage.LocalStorage
	oci        *storage.OCIStorage
	logger     *slog.Logger
	hasFFmpeg  bool
	hasFFprobe bool
	onUpdate   func(fileID string)
}

func NewProcessor(database *db.DB, local *storage.LocalStorage, oci *storage.OCIStorage, logger *slog.Logger) *Processor {
	_, errFF := exec.LookPath("ffmpeg")
	_, errFP := exec.LookPath("ffprobe")
	return &Processor{
		queue:      make(chan Job, 32), // Bounded queue
		db:         database,
		local:      local,
		oci:        oci,
		logger:     logger,
		hasFFmpeg:  errFF == nil,
		hasFFprobe: errFP == nil,
	}
}

func (p *Processor) SetOnUpdate(fn func(fileID string)) {
	p.onUpdate = fn
}

func (p *Processor) Enqueue(job Job) {
	if job.Kind != "image" && job.Kind != "video" {
		return
	}
	if job.Kind == "video" && !p.hasFFmpeg {
		return
	}
	select {
	case p.queue <- job:
	default:
		p.logger.Debug("thumbnail queue full, skipping", "id", job.FileID)
	}
}

// Run starts a single background worker goroutine so CPU & RAM stay minimal.
func (p *Processor) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-p.queue:
			p.processJob(ctx, job)
		}
	}
}

func (p *Processor) processJob(ctx context.Context, job Job) {
	jobCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var localPath string
	var cleanupTmp bool

	if job.StorageType == storage.TypeLocal {
		var err error
		localPath, err = p.local.SafePath(job.Bucket, job.Filename)
		if err != nil {
			return
		}
	} else if job.StorageType == storage.TypeOCI && p.oci != nil {
		// Download to temp file for thumbnail generation (only for images <= 25MB)
		if job.Kind != "image" {
			return
		}
		res, err := p.oci.Get(jobCtx, job.Bucket, job.Filename, storage.GetOptions{})
		if err != nil {
			return
		}
		defer res.Body.Close()
		if res.Meta.Size > 25<<20 {
			return
		}
		tmp, err := p.local.CreateNamedTempFile("thumbsrc")
		if err != nil {
			return
		}
		localPath = tmp.Name()
		cleanupTmp = true
		bufPtr := storage.BufferPool.Get().(*[]byte)
		_, copyErr := tmp.ReadFrom(res.Body)
		storage.BufferPool.Put(bufPtr)
		_ = tmp.Close()
		if copyErr != nil {
			p.local.RemoveTempFile(localPath)
			return
		}
	} else {
		return
	}
	if cleanupTmp {
		defer p.local.RemoveTempFile(localPath)
	}

	thumbName := job.FileID + ".jpg"
	thumbDst, err := p.local.SafeThumbPath(thumbName)
	if err != nil {
		return
	}

	switch job.Kind {
	case "image":
		w, h, sz, err := generateImageThumb(localPath, thumbDst)
		if err != nil {
			p.logger.Debug("image thumb skipped", "id", job.FileID, "error", err)
			return
		}
		_ = p.db.UpdateFileMediaInfo(jobCtx, job.FileID, w, h, 0, thumbName, sz)
		if p.onUpdate != nil {
			p.onUpdate(job.FileID)
		}

	case "video":
		if !p.hasFFmpeg {
			return
		}
		durMs := probeDurationMs(jobCtx, localPath, p.hasFFprobe)
		sz, err := generateVideoThumb(jobCtx, localPath, thumbDst)
		if err != nil {
			p.logger.Debug("video thumb skipped", "id", job.FileID, "error", err)
			if durMs > 0 {
				_ = p.db.UpdateFileMediaInfo(jobCtx, job.FileID, 0, 0, durMs, "", 0)
				if p.onUpdate != nil {
					p.onUpdate(job.FileID)
				}
			}
			return
		}
		_ = p.db.UpdateFileMediaInfo(jobCtx, job.FileID, 0, 0, durMs, thumbName, sz)
		if p.onUpdate != nil {
			p.onUpdate(job.FileID)
		}
	}
}

func generateImageThumb(srcPath, dstPath string) (origW, origH int, thumbSize int64, err error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return 0, 0, 0, err
	}
	defer f.Close()

	// Check dimensions first to guard against decompression bombs
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		return cfg.Width, cfg.Height, 0, nil
	}
	if _, err := f.Seek(0, 0); err != nil {
		return cfg.Width, cfg.Height, 0, err
	}

	img, _, err := image.Decode(f)
	if err != nil {
		return cfg.Width, cfg.Height, 0, err
	}

	resized := resizeNearestBox(img, maxThumbWidth)
	tmpDst := dstPath + ".tmp"
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return cfg.Width, cfg.Height, 0, err
	}
	if err := jpeg.Encode(out, resized, &jpeg.Options{Quality: 78}); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDst)
		return cfg.Width, cfg.Height, 0, err
	}
	_ = out.Close()
	if err := os.Rename(tmpDst, dstPath); err != nil {
		_ = os.Remove(tmpDst)
		return cfg.Width, cfg.Height, 0, err
	}
	info, err := os.Stat(dstPath)
	if err != nil {
		return cfg.Width, cfg.Height, 0, err
	}
	return cfg.Width, cfg.Height, info.Size(), nil
}

// resizeNearestBox performs lightweight pure-Go downscaling with minimal allocations.
func resizeNearestBox(src image.Image, maxW int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= maxW {
		return src
	}
	dw := maxW
	dh := max(1, (sh*dw)/sw)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + (y*sh)/dh
		for x := 0; x < dw; x++ {
			sx := b.Min.X + (x*sw)/dw
			r, g, bl, a := src.At(sx, sy).RGBA()
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8(r >> 8),
				G: uint8(g >> 8),
				B: uint8(bl >> 8),
				A: uint8(a >> 8),
			})
		}
	}
	return dst
}

func generateVideoThumb(ctx context.Context, srcPath, dstPath string) (int64, error) {
	vctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tmpDst := dstPath + ".tmp.jpg"
	cmd := exec.CommandContext(vctx, "ffmpeg",
		"-nostdin", "-y", "-hide_banner", "-loglevel", "error",
		"-threads", "1",
		"-ss", "00:00:01",
		"-i", srcPath,
		"-an", "-sn", "-dn",
		"-vframes", "1",
		"-vf", "scale='min(480,iw)':-2",
		"-q:v", "5",
		tmpDst,
	)
	if err := cmd.Run(); err != nil {
		// Retry at 00:00:00 for very short (<1s) clips
		cmd2 := exec.CommandContext(vctx, "ffmpeg",
			"-nostdin", "-y", "-hide_banner", "-loglevel", "error",
			"-threads", "1",
			"-i", srcPath,
			"-an", "-sn", "-dn",
			"-vframes", "1",
			"-vf", "scale='min(480,iw)':-2",
			"-q:v", "5",
			tmpDst,
		)
		if err2 := cmd2.Run(); err2 != nil {
			_ = os.Remove(tmpDst)
			return 0, err2
		}
	}
	if err := os.Rename(tmpDst, dstPath); err != nil {
		_ = os.Remove(tmpDst)
		return 0, err
	}
	info, err := os.Stat(dstPath)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func probeDurationMs(ctx context.Context, srcPath string, hasFFprobe bool) int64 {
	if !hasFFprobe {
		return 0
	}
	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		srcPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	secs, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || secs <= 0 {
		return 0
	}
	return int64(secs * 1000)
}
