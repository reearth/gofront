package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPI(t *testing.T) {
	h := newHandler(newStore())
	do := func(method, path, body string) (int, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	steps := []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"GET", "/api/todos", "", 200, `[]`},
		{"POST", "/api/todos", `{"title":" Buy milk "}`, 201, `{"id":1,"title":"Buy milk","done":false}`},
		{"POST", "/api/todos", `{"title":""}`, 400, ""},
		{"PATCH", "/api/todos/1", `{"done":true}`, 200, `{"id":1,"title":"Buy milk","done":true}`},
		{"PATCH", "/api/todos/9", `{"done":true}`, 404, ""},
		{"GET", "/api/todos", "", 200, `[{"id":1,"title":"Buy milk","done":true}]`},
		{"DELETE", "/api/todos/1", "", 204, ""},
		{"GET", "/api/todos", "", 200, `[]`},
		{"GET", "/api/nope", "", 404, ""},
	}
	for _, s := range steps {
		code, body := do(s.method, s.path, s.body)
		if code != s.code || (s.want != "" && body != s.want) {
			t.Errorf("%s %s = %d %s, want %d %s", s.method, s.path, code, body, s.code, s.want)
		}
	}
}
