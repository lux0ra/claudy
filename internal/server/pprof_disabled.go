//go:build !pprof

package server

import "net/http"

func registerPprof(_ *http.ServeMux) {}
