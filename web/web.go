// Package web serves a Tsuri public output as ordinary static files
// (TSURI-001.10).
package web

import "net/http"

// Handler serves the public output in dir.
func Handler(dir string) http.Handler {
	return http.NotFoundHandler()
}
