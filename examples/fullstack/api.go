package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Todo is one item, as the API sends it.
type Todo struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// store keeps the todos in memory; they reset when the server restarts.
type store struct {
	mu     sync.Mutex
	todos  []Todo
	nextID int
}

func newStore() *store { return &store{nextID: 1} }

func (s *store) list(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	todos := slices.Clone(s.todos)
	s.mu.Unlock()
	if todos == nil {
		todos = []Todo{}
	}
	writeJSON(w, http.StatusOK, todos)
}

func (s *store) add(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title string `json:"title"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || len(title) > 200 {
		http.Error(w, "title must be 1 to 200 bytes", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	t := Todo{ID: s.nextID, Title: title}
	s.nextID++
	s.todos = append(s.todos, t)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, t)
}

func (s *store) update(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Done *bool `json:"done"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Done == nil {
		http.Error(w, `"done" is required`, http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(r)
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	s.todos[i].Done = *in.Done
	writeJSON(w, http.StatusOK, s.todos[i])
}

func (s *store) remove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(r)
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	s.todos = slices.Delete(s.todos, i, i+1)
	w.WriteHeader(http.StatusNoContent)
}

// find returns the index of the todo named by the {id} of the path, or -1.
// The caller holds s.mu.
func (s *store) find(r *http.Request) int {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		return -1
	}
	return slices.IndexFunc(s.todos, func(t Todo) bool { return t.ID == id })
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
