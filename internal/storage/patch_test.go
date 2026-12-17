package storage

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestMultipartErrorAndPhysicalBackup(t *testing.T) {
	var backup, abort bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/private-backups/db-backups/a.db":
			backup = true
		case q.Has("uploads"):
			io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>abc</UploadId></InitiateMultipartUploadResult>")
		case r.Method == "PUT":
			w.Header().Set("ETag", "part")
		case r.Method == "POST":
			io.WriteString(w, "<Error><Code>InternalError</Code></Error>")
		case r.Method == "DELETE":
			abort = true
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	st, e := NewS3Storage(S3Config{Endpoint: srv.URL, ProviderPreset: "custom", AccessKeyID: "test", SecretAccessKey: "test", Region: "us-east-1", ForcePathStyle: true})
	if e != nil {
		t.Fatal(e)
	}
	data := bytes.NewReader([]byte("abc"))
	if _, e = st.PutBackup(t.Context(), "private-backups", "db-backups/a.db", data, 3, ""); e != nil {
		t.Fatal(e)
	}
	if _, e = st.Put(t.Context(), "unknown", "a.db", data, 3, ""); e == nil {
		t.Fatal("unknown bucket accepted")
	}
	data.Seek(0, 0)
	if _, e = st.putMultipart(t.Context(), "screenshots", "a.bin", data, 3, ""); e == nil {
		t.Fatal("error XML accepted")
	}
	srv.Close()
	if !backup || !abort {
		t.Fatalf("backup=%v abort=%v", backup, abort)
	}
}
func TestParentSymlinkConfined(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	l, e := NewLocalStorage(base, 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	name := "A11111111111.txt"
	if e = os.WriteFile(filepath.Join(outside, name), []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(filepath.Join(base, "files"), filepath.Join(base, "old")); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(outside, filepath.Join(base, "files")); e != nil {
		t.Fatal(e)
	}
	if e = l.Delete(t.Context(), "files", name); e == nil {
		t.Fatal("accepted parent symlink")
	}
	if _, e = os.Stat(filepath.Join(outside, name)); e != nil {
		t.Fatal(e)
	}
}

func TestLocalNoClobber(t *testing.T) {
	l, e := NewLocalStorage(t.TempDir(), 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	name := "A11111111111.txt"
	p, e := l.SafePath("files", name)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	tmp, e := l.CreateTempFile()
	if e != nil {
		t.Fatal(e)
	}
	tmp.Close()
	if _, _, e = l.CommitTempFile(tmp.Name(), "files", name); e == nil {
		t.Error("replaced existing file")
	}
	if data, e := os.ReadFile(p); e != nil || string(data) != "original" {
		t.Fatal("lost original")
	}
}
