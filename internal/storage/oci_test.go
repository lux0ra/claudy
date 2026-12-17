package storage

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
)

func TestOCIConditionalPublishAndRead(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encoded := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	provider := common.NewRawConfigurationProvider("tenant", "user", "us-ashburn-1", "fixture", string(encoded), nil)
	client, err := objectstorage.NewObjectStorageClientWithConfigurationProvider(provider)
	if err != nil {
		t.Fatal(err)
	}
	const name = "A11111111111.txt"
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/n/ns/b/shared/o/"+name) || r.Header.Get("Authorization") == "" {
			t.Error("wrong bucket or unsigned request")
		}
		switch r.Method {
		case "PUT":
			data, e := io.ReadAll(r.Body)
			if e != nil || string(data) != "abcd" || r.Header.Get("If-None-Match") != "*" {
				t.Error("unsafe OCI publication")
			}
		case "HEAD":
			w.Header().Set("Content-Length", "4")
		case "GET":
			if r.Header.Get("Range") != "bytes=1-2" {
				t.Error("missing range")
			}
			w.Header().Set("Content-Range", "bytes 1-2/4")
			w.WriteHeader(206)
			io.WriteString(w, "bc")
		case "DELETE":
			w.WriteHeader(404)
		default:
			t.Error("unexpected request")
		}
	}))
	defer mock.Close()
	client.Host = mock.URL
	o := &OCIStorage{client: client, namespace: "ns", screenshotsBucket: "shared"}
	ctx := t.Context()
	if _, e := o.Put(ctx, "files", name, strings.NewReader("abcd"), 4, "text/plain"); e != nil {
		t.Fatal(e)
	}
	if m, e := o.Head(ctx, "files", name); e != nil || m.Size != 4 {
		t.Fatal("HEAD", e)
	}
	res, e := o.Get(ctx, "files", name, GetOptions{Range: "bytes=1-2"})
	if e != nil {
		t.Fatal(e)
	}
	data, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || string(data) != "bc" || res.StatusCode != 206 {
		t.Fatal("range response", e)
	}
	if e = o.Delete(ctx, "files", name); e != nil {
		t.Fatal(e)
	}
}
