package server

import (
	"context"
	"io"
	"net/http"

	"macshot-go/internal/storage"
)

// Reservations cover queued buffers as well as bytes already written to temp files.
// Resumable reservations live in SQLite and survive process restarts.
type diskReservation struct {
	s             *Server
	size, written int64
}

func (s *Server) checkReservation(ctx context.Context, n int64) error {
	u, e := s.db.StorageUsage(ctx)
	if e != nil {
		return e
	}
	total, left, e := s.db.Reserved(ctx)
	if e != nil {
		return e
	}
	return s.local.CheckSpace(n+left+s.unwritten, u.LocalPhysicalBytes+total-left+s.reserved-s.unwritten)
}

func (d *diskReservation) grow(ctx context.Context, n int64) error {
	if n <= d.size {
		return nil
	}
	s := d.s
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	extra := n - d.size
	if extra < 4<<20 && s.checkReservation(ctx, 4<<20) == nil {
		extra = 4 << 20
	} else if e := s.checkReservation(ctx, extra); e != nil {
		return e
	}
	s.reserved += extra
	s.unwritten += extra
	d.size += extra
	return nil
}

func (d *diskReservation) release() {
	s := d.s
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	s.reserved -= d.size
	s.unwritten -= d.size - d.written
}

type reservedWriter struct {
	d   *diskReservation
	out io.Writer
}

func (d *diskReservation) writer(w io.Writer) io.Writer { return reservedWriter{d, w} }

func (w reservedWriter) Write(p []byte) (int, error) {
	n, e := w.out.Write(p)
	s := w.d.s
	s.spaceMu.Lock()
	s.unwritten -= int64(n)
	w.d.written += int64(n)
	s.spaceMu.Unlock()
	return n, e
}

func (s *Server) typeLimit(f storage.DetectedFormat) int64 {
	if f.IsImage {
		return s.cfg.MaxImageSizeBytes
	}
	if f.IsVideo {
		return s.cfg.MaxVideoSizeBytes
	}
	return s.cfg.MaxFileSizeBytes
}

func (s *Server) uploadSlot(w http.ResponseWriter) func() {
	select {
	case s.uploadSem <- struct{}{}:
		if s.analytics != nil {
			s.analytics.IncActiveUpload()
		}
		return func() {
			<-s.uploadSem
			if s.analytics != nil {
				s.analytics.DecActiveUpload()
			}
		}
	default:
		jsonError(w, 429, "Too many concurrent uploads, try again shortly")
		return nil
	}
}
