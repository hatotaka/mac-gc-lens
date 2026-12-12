//go:build darwin

package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestAPIErrorUsesLanguageIndependentCode(t *testing.T) {
	a := newApp()
	a.host = "127.0.0.1:12345"
	a.token = "test-token"
	for _, tc := range []struct {
		path, auth, code string
		status           int
	}{
		{"/api/status", "", "unauthorized", 401},
		{"/api/node?id=999", "Bearer test-token", "node-not-found", 404},
	} {
		r := httptest.NewRequest("GET", "http://"+a.host+tc.path, nil)
		r.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		var data struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &data); e != nil {
			t.Fatal(e)
		}
		if w.Code != tc.status || data.Code != tc.code || data.Detail != "" {
			t.Fatalf("unexpected error: %d %+v", w.Code, data)
		}
	}
}
