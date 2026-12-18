package server

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"macshot-go/internal/auth"
	"macshot-go/internal/db"
	"macshot-go/internal/storage"
)

func TestOCIFilesAndProbeErrors(t *testing.T) {
	home, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("HOME", home)
	if e = os.Mkdir(filepath.Join(home, ".oci"), 0700); e != nil {
		t.Fatal(e)
	}
	trusted := filepath.Join(home, ".oci", "config")
	other := filepath.Join(home, "secret")
	for _, file := range []string{trusted, other} {
		if e = os.WriteFile(file, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.Symlink(other, filepath.Join(home, ".oci", "link")); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{other, "~/.oci/link", "~/.oci/../secret", "/etc/passwd"} {
		if _, e = checkedOCIPath(name, ""); e == nil {
			t.Fatal(name)
		}
	}
	if got, e := checkedOCIPath("~/.oci/config", ""); e != nil || got != trusted {
		t.Fatal(got, e)
	}
	if _, e = checkedOCIPath(other, other); e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	replyProbe(w, storage.OCITestResult{Error: "internal-secret"})
	if strings.Contains(w.Body.String(), "internal-secret") {
		t.Fatal("leaked upstream error")
	}
	w = httptest.NewRecorder()
	(&Server{}).handleOCITest(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"config_path":"/etc/passwd"}`)))
	if strings.Contains(w.Body.String(), "passwd") || !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatal(w.Body.String())
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	reads, writes int
}

func (d *deadlineRecorder) SetReadDeadline(time.Time) error  { d.reads++; return nil }
func (d *deadlineRecorder) SetWriteDeadline(time.Time) error { d.writes++; return nil }
func TestTransferDeadlinesRenew(t *testing.T) {
	d := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	b := transferBody{ReadCloser: io.NopCloser(bytes.NewBufferString("ab")), controller: http.NewResponseController(d)}
	w := &statusRecorder{ResponseWriter: d}
	for range 2 {
		b.remaining = 0
		w.refresh = time.Time{}
		p := make([]byte, 1)
		if _, e := b.Read(p); e != nil {
			t.Fatal(e)
		}
		if _, e := w.Write(p); e != nil {
			t.Fatal(e)
		}
	}
	if d.reads != 2 || d.writes != 2 || d.Body.String() != "ab" {
		t.Fatal(d.reads, d.writes)
	}
}

func TestResumableCompletionRevalidatesContent(t *testing.T) {
	for _, tc := range []struct {
		data   string
		status int
	}{
		{"\x89PNG\r\n\x1a\nmore", 413}, {"short", 400}, {"longer than twelve", 400},
	} {
		s, _, _ := integrityServer(t, "")
		s.auth = auth.NewManager("fixture", "", make([]byte, 32), false)
		s.cfg.MaxImageSizeBytes = 4
		s.cfg.MaxFileSizeBytes = 1024
		tmp, err := s.local.CreateNamedTempFile("resumable")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tmp.WriteString(tc.data); err != nil {
			t.Fatal(err)
		}
		if err = tmp.Close(); err != nil {
			t.Fatal(err)
		}
		sess := db.UploadSession{ID: "A11111111111", OwnerHash: "tok:" + auth.HashToken("fixture"), TempPath: tmp.Name(), TotalSize: 12, UploadedBytes: 12, OriginalName: "fake.bin", ExpiresAt: time.Now().Add(time.Hour)}
		if err = s.db.CreateUploadSession(t.Context(), sess); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/", nil)
		r.SetPathValue("id", sess.ID)
		r.Header.Set("X-Upload-Token", "fixture")
		w := httptest.NewRecorder()
		s.handleResumableComplete(w, r)
		if w.Code != tc.status {
			t.Fatalf("got %d %s", w.Code, w.Body.String())
		}
		if _, err = s.db.GetUploadSession(t.Context(), sess.ID); err != nil {
			t.Fatal(err)
		}
	}
}
