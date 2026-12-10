package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPI(t *testing.T) {
	h := newHandler(func(name string) string { return "value of " + name })
	for _, c := range []struct {
		path string
		code int
		want string
	}{
		{"/api/hello", 200, `{"message":"value of GREETING"}`},
		{"/api/nope", 404, ""},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", c.path, nil))
		if body := strings.TrimSpace(rec.Body.String()); rec.Code != c.code || (c.want != "" && body != c.want) {
			t.Errorf("GET %s = %d %s, want %d %s", c.path, rec.Code, body, c.code, c.want)
		}
	}
}
