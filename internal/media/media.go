package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

const (
	maxDecodePixels = 25_000_000 // Guard against decompression bombs (25 MP max for thumbnails)
	maxThumbWidth   = 480
	matteBG         = 10 // #0a0a0a background for transparent thumbnails
)

var (
	thumbReaderPool = sync.Pool{
		New: func() any { return bufio.NewReaderSize(nil, 64*1024) },
	}
	thumbWriterPool = sync.Pool{
		New: func() any { return bufio.NewWriterSize(nil, 64*1024) },
	}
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
	ociRef     atomic.Pointer[storage.ObjectHolder]
	logger     *slog.Logger
	hasFFmpeg  bool
	hasFFprobe bool
	onUpdate   func(fileID string)
}

func NewProcessor(database *db.DB, local *storage.LocalStorage, oci storage.ObjectBackend, logger *slog.Logger) *Processor {
	_, errFF := exec.LookPath("ffmpeg")
	_, errFP := exec.LookPath("ffprobe")
	p := &Processor{
		queue:      make(chan Job, 32), // Bounded queue
		db:         database,
		local:      local,
		logger:     logger,
		hasFFmpeg:  errFF == nil,
		hasFFprobe: errFP == nil,
	}
	p.SetObjectBackend(oci)
	return p
}

func (p *Processor) SetObjectBackend(b storage.ObjectBackend) {
	if b == nil {
		p.ociRef.Store(nil)
		return
	}
	p.ociRef.Store(&storage.ObjectHolder{Backend: b})
}

func (p *Processor) getObject() storage.ObjectBackend {
	h := p.ociRef.Load()
	if h == nil {
		return nil
	}
	return h.Backend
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

	var src *os.File
	if job.StorageType == storage.TypeLocal {
		obj, err := p.local.Get(jobCtx, job.Bucket, job.Filename, storage.GetOptions{})
		if err != nil {
			return
		}
		defer obj.Body.Close()
		var ok bool
		src, ok = obj.Body.(*os.File)
		if !ok || src == nil {
			return
		}
	} else if job.StorageType == storage.TypeOCI {
		obj := p.getObject()
		if obj == nil || job.Kind != "image" {
			return
		}
		res, err := obj.Get(jobCtx, job.Bucket, job.Filename, storage.GetOptions{})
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
		src = tmp
		defer p.local.RemoveTempFile(tmp.Name())
		defer tmp.Close()
		bufPtr := storage.BufferPool.Get().(*[]byte)
		nRead, copyErr := io.CopyBuffer(tmp, io.LimitReader(res.Body, (25<<20)+1), *bufPtr)
		storage.BufferPool.Put(bufPtr)
		if _, err := tmp.Seek(0, 0); err != nil || copyErr != nil || nRead > 25<<20 {
			return
		}
	} else {
		return
	}
	if job.Kind == "audio" {
		if p.hasFFprobe {
			meta := probeMedia(jobCtx, src, true)
			if meta.DurationMs > 0 || meta.AudioCodec != "" || meta.Bitrate > 0 || meta.SampleRate > 0 {
				_ = p.db.UpdateFileRichMeta(jobCtx, job.FileID, meta)
				if p.onUpdate != nil {
					p.onUpdate(job.FileID)
				}
			}
		}
		return
	}
	if job.Kind != "image" && (job.Kind != "video" || !p.hasFFmpeg) {
		return
	}
	out, err := p.local.CreateNamedTempFile("thumb")
	if err != nil {
		return
	}
	defer p.local.RemoveTempFile(out.Name())
	defer out.Close()
	var w, h int
	var duration int64
	var rich db.FileRichMeta
	if job.Kind == "image" {
		if cfg, fmtName, dErr := image.DecodeConfig(src); dErr == nil {
			rich.Width = cfg.Width
			rich.Height = cfg.Height
			rich.MediaFormat = strings.ToLower(fmtName)
		}
		_, _ = src.Seek(0, 0)
		w, h, err = writeImageThumb(src, out)
	} else {
		rich = probeMedia(jobCtx, src, p.hasFFprobe)
		duration = rich.DurationMs
		w, h = rich.Width, rich.Height
		err = generateVideoThumb(jobCtx, src, out)
	}
	info, statErr := out.Stat()
	closeErr := out.Close()
	name := job.FileID + ".jpg"
	var size int64
	if err != nil || statErr != nil || closeErr != nil || info.Size() == 0 {
		if duration == 0 && rich.VideoCodec == "" && rich.MediaFormat == "" {
			return
		}
		name = ""
	} else {
		if err = p.local.CommitThumb(out.Name(), name); err != nil {
			return
		}
		size = info.Size()
	}
	if e := p.db.UpdateFileMediaInfo(jobCtx, job.FileID, w, h, duration, name, size); e != nil {
		if e == db.ErrNotFound && name != "" {
			p.local.DeleteThumb(name)
		}
		return
	}
	if rich.MediaFormat != "" || rich.VideoCodec != "" || rich.AudioCodec != "" || rich.FPS > 0 || rich.Bitrate > 0 || rich.SampleRate > 0 {
		_ = p.db.UpdateFileRichMeta(jobCtx, job.FileID, rich)
	}
	if p.onUpdate != nil {
		p.onUpdate(job.FileID)
	}
}

func writeImageThumb(f io.ReadSeeker, out io.Writer) (int, int, error) {
	// Check dimensions first to guard against decompression bombs
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		return cfg.Width, cfg.Height, nil
	}
	if _, err := f.Seek(0, 0); err != nil {
		return cfg.Width, cfg.Height, err
	}

	br := thumbReaderPool.Get().(*bufio.Reader)
	br.Reset(f)
	img, _, err := image.Decode(br)
	br.Reset(nil)
	thumbReaderPool.Put(br)
	if err != nil {
		return cfg.Width, cfg.Height, err
	}

	resized := resizeAreaFast(img, maxThumbWidth)
	bw := thumbWriterPool.Get().(*bufio.Writer)
	bw.Reset(out)
	encErr := jpeg.Encode(bw, resized, &jpeg.Options{Quality: 78})
	if encErr == nil {
		encErr = bw.Flush()
	}
	bw.Reset(nil)
	thumbWriterPool.Put(bw)
	return cfg.Width, cfg.Height, encErr
}

// resizeAreaFast downscales images with integer area averaging and zero per-pixel interface allocations.
func resizeAreaFast(src image.Image, maxW int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || sw <= maxW {
		return src
	}
	dw := maxW
	dh := max(1, (sh*dw)/sw)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	var x0Arr [maxThumbWidth]int
	var x1Arr [maxThumbWidth]int
	x0s := x0Arr[:dw]
	x1s := x1Arr[:dw]
	for x := 0; x < dw; x++ {
		x0 := (x * sw) / dw
		x1 := ((x + 1) * sw) / dw
		if x1 <= x0 {
			x1 = min(sw, x0+1)
		}
		x0s[x] = x0
		x1s[x] = x1
	}

	switch s := src.(type) {
	case *image.RGBA:
		pix := s.Pix
		stride := s.Stride
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < dh; y++ {
			sy0 := (y * sh) / dh
			sy1 := max(sy0+1, min(sh, ((y+1)*sh)/dh))
			rowDst := y * dStride
			for x := 0; x < dw; x++ {
				sx0, sx1 := x0s[x], x1s[x]
				var sr, sg, sb, saInv, count uint32
				for sy := sy0; sy < sy1; sy++ {
					rowOff := (b.Min.Y+sy-s.Rect.Min.Y)*stride + (b.Min.X-s.Rect.Min.X)*4
					p := pix[rowOff+sx0*4 : rowOff+sx1*4]
					for i := 0; i < len(p); i += 4 {
						sr += uint32(p[i])
						sg += uint32(p[i+1])
						sb += uint32(p[i+2])
						saInv += 255 - uint32(p[i+3])
						count++
					}
				}
				if saInv > 0 {
					bg := (matteBG * saInv) / 255
					sr += bg
					sg += bg
					sb += bg
				}
				o := rowDst + x*4
				dPix[o] = uint8(sr / count)
				dPix[o+1] = uint8(sg / count)
				dPix[o+2] = uint8(sb / count)
				dPix[o+3] = 255
			}
		}
		return dst

	case *image.NRGBA:
		pix := s.Pix
		stride := s.Stride
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < dh; y++ {
			sy0 := (y * sh) / dh
			sy1 := max(sy0+1, min(sh, ((y+1)*sh)/dh))
			rowDst := y * dStride
			for x := 0; x < dw; x++ {
				sx0, sx1 := x0s[x], x1s[x]
				var sr, sg, sb, count uint32
				for sy := sy0; sy < sy1; sy++ {
					rowOff := (b.Min.Y+sy-s.Rect.Min.Y)*stride + (b.Min.X-s.Rect.Min.X)*4
					p := pix[rowOff+sx0*4 : rowOff+sx1*4]
					for i := 0; i < len(p); i += 4 {
						a := uint32(p[i+3])
						if a == 255 {
							sr += uint32(p[i])
							sg += uint32(p[i+1])
							sb += uint32(p[i+2])
						} else {
							inv := 255 - a
							sr += (uint32(p[i])*a + matteBG*inv) / 255
							sg += (uint32(p[i+1])*a + matteBG*inv) / 255
							sb += (uint32(p[i+2])*a + matteBG*inv) / 255
						}
						count++
					}
				}
				o := rowDst + x*4
				dPix[o] = uint8(sr / count)
				dPix[o+1] = uint8(sg / count)
				dPix[o+2] = uint8(sb / count)
				dPix[o+3] = 255
			}
		}
		return dst

	case *image.YCbCr:
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < dh; y++ {
			sy0 := (y * sh) / dh
			sy1 := max(sy0+1, min(sh, ((y+1)*sh)/dh))
			rowDst := y * dStride
			for x := 0; x < dw; x++ {
				sx0, sx1 := x0s[x], x1s[x]
				var sr, sg, sb, count uint32
				for sy := sy0; sy < sy1; sy++ {
					py := b.Min.Y + sy
					for sx := sx0; sx < sx1; sx++ {
						px := b.Min.X + sx
						yi := s.YOffset(px, py)
						ci := s.COffset(px, py)
						r, g, bl := color.YCbCrToRGB(s.Y[yi], s.Cb[ci], s.Cr[ci])
						sr += uint32(r)
						sg += uint32(g)
						sb += uint32(bl)
						count++
					}
				}
				o := rowDst + x*4
				dPix[o] = uint8(sr / count)
				dPix[o+1] = uint8(sg / count)
				dPix[o+2] = uint8(sb / count)
				dPix[o+3] = 255
			}
		}
		return dst

	case *image.Paletted:
		var pal [256][3]uint8
		for idx, c := range s.Palette {
			if idx >= 256 {
				break
			}
			r, g, bl, a := c.RGBA()
			if a == 0xffff {
				pal[idx] = [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8)}
			} else {
				inv := 0xffff - a
				pal[idx] = [3]uint8{
					uint8(((r>>8)*a + matteBG*inv) / 0xffff),
					uint8(((g>>8)*a + matteBG*inv) / 0xffff),
					uint8(((bl>>8)*a + matteBG*inv) / 0xffff),
				}
			}
		}
		pix := s.Pix
		stride := s.Stride
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < dh; y++ {
			sy0 := (y * sh) / dh
			sy1 := max(sy0+1, min(sh, ((y+1)*sh)/dh))
			rowDst := y * dStride
			for x := 0; x < dw; x++ {
				sx0, sx1 := x0s[x], x1s[x]
				var sr, sg, sb, count uint32
				for sy := sy0; sy < sy1; sy++ {
					rowOff := (b.Min.Y+sy-s.Rect.Min.Y)*stride + (b.Min.X - s.Rect.Min.X)
					for sx := sx0; sx < sx1; sx++ {
						c := pal[pix[rowOff+sx]]
						sr += uint32(c[0])
						sg += uint32(c[1])
						sb += uint32(c[2])
						count++
					}
				}
				o := rowDst + x*4
				dPix[o] = uint8(sr / count)
				dPix[o+1] = uint8(sg / count)
				dPix[o+2] = uint8(sb / count)
				dPix[o+3] = 255
			}
		}
		return dst

	default:
		dPix := dst.Pix
		dStride := dst.Stride
		for y := 0; y < dh; y++ {
			sy0 := (y * sh) / dh
			sy1 := max(sy0+1, min(sh, ((y+1)*sh)/dh))
			rowDst := y * dStride
			for x := 0; x < dw; x++ {
				sx0, sx1 := x0s[x], x1s[x]
				var sr, sg, sb, count uint32
				for sy := sy0; sy < sy1; sy++ {
					py := b.Min.Y + sy
					for sx := sx0; sx < sx1; sx++ {
						r, g, bl, _ := src.At(b.Min.X+sx, py).RGBA()
						sr += r >> 8
						sg += g >> 8
						sb += bl >> 8
						count++
					}
				}
				o := rowDst + x*4
				dPix[o] = uint8(sr / count)
				dPix[o+1] = uint8(sg / count)
				dPix[o+2] = uint8(sb / count)
				dPix[o+3] = 255
			}
		}
		return dst
	}
}

// Pass an already confined descriptor, keeping the input seekable for MP4.
// Only accept supported containers on the inherited descriptor. Disable
// network and playlist protocols, and keep application credentials out of env.
func mediaCommand(ctx context.Context, tool string, args ...string) *exec.Cmd {
	opts := []string{"-protocol_whitelist", "file,pipe", "-format_whitelist", "mov,matroska,webm,avi", "-max_alloc", "67108864"}
	cmd := exec.CommandContext(ctx, tool, append(opts, args...)...)
	cmd.Env = []string{"LANG=C"}
	return cmd
}

func generateVideoThumb(ctx context.Context, src, out *os.File) error {
	vctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var err error
	for _, seek := range []string{"00:00:01", "00:00:00"} {
		if err = out.Truncate(0); err != nil {
			return err
		}
		if _, err = out.Seek(0, 0); err != nil {
			return err
		}
		if _, err = src.Seek(0, 0); err != nil {
			return err
		}
		cmd := mediaCommand(vctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-threads", "1", "-ss", seek, "-t", "5", "-i", "/dev/fd/3", "-an", "-sn", "-dn", "-vframes", "1", "-max_muxing_queue_size", "256", "-vf", "scale='min(480,iw)':-2", "-q:v", "5", "-f", "image2pipe", "-c:v", "mjpeg", "pipe:1")
		cmd.ExtraFiles = []*os.File{src}
		cmd.Stdout = out
		err = cmd.Run()
		if info, e := out.Stat(); err == nil && e == nil && info.Size() > 0 {
			return nil
		}
	}
	return err
}
// ExtractImageMeta extracts image format and dimensions without decoding pixel data.
func ExtractImageMeta(r io.ReadSeeker) (db.FileRichMeta, error) {
	cfg, fmtName, err := image.DecodeConfig(r)
	if err != nil {
		return db.FileRichMeta{}, err
	}
	return db.FileRichMeta{
		Width:       cfg.Width,
		Height:      cfg.Height,
		MediaFormat: strings.ToLower(fmtName),
	}, nil
}

// ExtractMediaMeta runs a single confined ffprobe call if available on the host.
// Returns zero-value metadata gracefully when ffprobe is not installed.
func (p *Processor) ExtractMediaMeta(ctx context.Context, src *os.File) db.FileRichMeta {
	if p == nil || !p.hasFFprobe || src == nil {
		return db.FileRichMeta{}
	}
	return probeMedia(ctx, src, true)
}

func (p *Processor) HasFFprobe() bool {
	return p != nil && p.hasFFprobe
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() >= b.max {
		return len(p), nil
	}
	rem := b.max - b.buf.Len()
	if len(p) > rem {
		p = p[:rem]
	}
	return b.buf.Write(p)
}

func parseFrameRate(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0/0" {
		return 0
	}
	if numStr, denStr, ok := strings.Cut(raw, "/"); ok {
		num, err1 := strconv.ParseFloat(numStr, 64)
		den, err2 := strconv.ParseFloat(denStr, 64)
		if err1 != nil || err2 != nil || den <= 0 || num <= 0 {
			return 0
		}
		fps := num / den
		if fps > 1000 {
			return 0
		}
		return float64(int(fps*100+0.5)) / 100
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v <= 0 || v > 1000 {
		return 0
	}
	return float64(int(v*100+0.5)) / 100
}

func probeDurationMs(ctx context.Context, src *os.File, hasFFprobe bool) int64 {
	return probeMedia(ctx, src, hasFFprobe).DurationMs
}

func probeMedia(ctx context.Context, src *os.File, hasFFprobe bool) db.FileRichMeta {
	var m db.FileRichMeta
	if !hasFFprobe || src == nil {
		return m
	}
	if _, err := src.Seek(0, 0); err != nil {
		return m
	}
	pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	opts := []string{
		"-protocol_whitelist", "file,pipe",
		"-format_whitelist", "mov,matroska,webm,avi,mp3,flac,ogg,wav,aac,opus",
		"-max_alloc", "67108864",
		"-v", "error",
		"-show_format",
		"-show_streams",
		"-of", "json",
		"/dev/fd/3",
	}
	cmd := exec.CommandContext(pctx, "ffprobe", opts...)
	cmd.Env = []string{"LANG=C"}
	cmd.ExtraFiles = []*os.File{src}
	out := &limitedBuffer{max: 256 * 1024}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return m
	}
	var parsed struct {
		Format struct {
			FormatName string `json:"format_name"`
			Duration   string `json:"duration"`
			BitRate    string `json:"bit_rate"`
		} `json:"format"`
		Streams []struct {
			CodecType    string `json:"codec_type"`
			CodecName    string `json:"codec_name"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			AvgFrameRate string `json:"avg_frame_rate"`
			RFrameRate   string `json:"r_frame_rate"`
			SampleRate   string `json:"sample_rate"`
			BitRate      string `json:"bit_rate"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out.buf.Bytes(), &parsed); err != nil {
		return m
	}
	if fn := strings.TrimSpace(parsed.Format.FormatName); fn != "" {
		if first, _, ok := strings.Cut(fn, ","); ok {
			m.MediaFormat = first
		} else {
			m.MediaFormat = fn
		}
	}
	if secs, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && secs > 0 {
		m.DurationMs = int64(secs * 1000)
	}
	if br, err := strconv.ParseInt(strings.TrimSpace(parsed.Format.BitRate), 10, 64); err == nil && br > 0 {
		m.Bitrate = br
	}
	for _, st := range parsed.Streams {
		switch st.CodecType {
		case "video":
			if m.VideoCodec == "" {
				m.VideoCodec = st.CodecName
			}
			if m.Width == 0 && st.Width > 0 {
				m.Width = st.Width
			}
			if m.Height == 0 && st.Height > 0 {
				m.Height = st.Height
			}
			if m.FPS == 0 {
				if fps := parseFrameRate(st.AvgFrameRate); fps > 0 {
					m.FPS = fps
				} else {
					m.FPS = parseFrameRate(st.RFrameRate)
				}
			}
		case "audio":
			if m.AudioCodec == "" {
				m.AudioCodec = st.CodecName
			}
			if m.SampleRate == 0 {
				if sr, err := strconv.Atoi(strings.TrimSpace(st.SampleRate)); err == nil && sr > 0 {
					m.SampleRate = sr
				}
			}
			if m.Bitrate == 0 {
				if br, err := strconv.ParseInt(strings.TrimSpace(st.BitRate), 10, 64); err == nil && br > 0 {
					m.Bitrate = br
				}
			}
		}
	}
	return m
}
