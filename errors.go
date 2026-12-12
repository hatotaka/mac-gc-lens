//go:build darwin

package main

import (
	"errors"
	"net/http"
)

type codedError struct{ code string }

func (e *codedError) Error() string { return e.code }
func coded(code string) error       { return &codedError{code} }
func errorCode(err error) string {
	var e *codedError
	if errors.As(err, &e) {
		return e.code
	}
	return "scan-failed"
}
func errorDetail(err error) string {
	var e *codedError
	if errors.As(err, &e) {
		return ""
	}
	return err.Error()
}
func noteError(err error) (string, string) {
	var e *codedError
	if errors.As(err, &e) {
		return e.code, ""
	}
	return "os-error", err.Error()
}
func writeAPIError(w http.ResponseWriter, code, detail string, status int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	writeJSON(w, map[string]string{"code": code, "detail": detail})
}
