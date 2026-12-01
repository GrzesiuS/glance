package glance

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const defaultTodoListID = "default"

type todoItem struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Checked   bool   `json:"checked"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type todoStore struct {
	mu       sync.Mutex
	filePath string
	lists    map[string][]todoItem
}

func newTodoStore(configPath string) *todoStore {
	dir := filepath.Dir(configPath)
	if dir == "" || dir == "." {
		dir = "config"
	}
	store := &todoStore{
		filePath: filepath.Join(dir, "todos.json"),
		lists:    make(map[string][]todoItem),
	}
	_ = store.loadLocked()
	return store
}

func normalizeTodoListID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return defaultTodoListID
	}
	return id
}

func generateTodoID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("t-%d", time.Now().UnixNano())
	}
	return "t-" + hex.EncodeToString(b)
}

func (s *todoStore) loadLocked() error {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			s.lists = make(map[string][]todoItem)
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		s.lists = make(map[string][]todoItem)
		return nil
	}
	var parsed map[string][]todoItem
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	if parsed == nil {
		parsed = make(map[string][]todoItem)
	}
	s.lists = parsed
	return nil
}

func (s *todoStore) saveLocked() error {
	data, err := json.MarshalIndent(s.lists, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	tmpPath := s.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0644); err == nil {
		if err := os.Rename(tmpPath, s.filePath); err == nil {
			return nil
		}
		_ = os.Remove(tmpPath)
	}

	return os.WriteFile(s.filePath, data, 0644)
}

func (s *todoStore) List(listID, filter string) []todoItem {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.loadLocked()
	key := normalizeTodoListID(listID)
	items := s.lists[key]
	if items == nil {
		return []todoItem{}
	}

	filter = strings.ToLower(strings.TrimSpace(filter))
	out := make([]todoItem, 0, len(items))
	for _, it := range items {
		switch filter {
		case "pending", "open", "active", "todo":
			if it.Checked {
				continue
			}
		case "completed", "done", "checked":
			if !it.Checked {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func (s *todoStore) Replace(listID string, items []todoItem) ([]todoItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.loadLocked()
	key := normalizeTodoListID(listID)
	now := time.Now().UTC().Format(time.RFC3339)

	cleaned := make([]todoItem, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" {
			it.ID = generateTodoID()
		}
		if it.CreatedAt == "" {
			it.CreatedAt = now
		}
		cleaned = append(cleaned, it)
	}

	s.lists[key] = cleaned
	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return cleaned, nil
}

func (s *todoStore) Add(listID string, texts []string) ([]todoItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.loadLocked()
	key := normalizeTodoListID(listID)
	now := time.Now().UTC().Format(time.RFC3339)

	var added []todoItem
	for _, t := range texts {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		item := todoItem{
			ID:        generateTodoID(),
			Text:      t,
			Checked:   false,
			CreatedAt: now,
		}
		s.lists[key] = append(s.lists[key], item)
		added = append(added, item)
	}

	if len(added) == 0 {
		return nil, errors.New("brak treści zadania do dodania")
	}

	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return added, nil
}

func findTodoIndex(items []todoItem, id, textQuery string) int {
	id = strings.TrimSpace(id)
	textQuery = strings.ToLower(strings.TrimSpace(textQuery))

	if id != "" {
		for i, it := range items {
			if it.ID == id {
				return i
			}
		}
	}
	if textQuery != "" {
		for i, it := range items {
			if strings.ToLower(strings.TrimSpace(it.Text)) == textQuery {
				return i
			}
		}
		for i, it := range items {
			if strings.Contains(strings.ToLower(it.Text), textQuery) {
				return i
			}
		}
	}
	return -1
}

func (s *todoStore) Toggle(listID, id, textQuery string, checked *bool) (*todoItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.loadLocked()
	key := normalizeTodoListID(listID)
	items := s.lists[key]
	idx := findTodoIndex(items, id, textQuery)
	if idx < 0 {
		return nil, errors.New("nie znaleziono zadania")
	}

	if checked != nil {
		items[idx].Checked = *checked
	} else {
		items[idx].Checked = !items[idx].Checked
	}
	s.lists[key] = items

	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	res := items[idx]
	return &res, nil
}

func (s *todoStore) Update(listID, id, textQuery, newText string) (*todoItem, error) {
	newText = strings.TrimSpace(newText)
	if newText == "" {
		return nil, errors.New("nowa treść zadania nie może być pusta")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.loadLocked()
	key := normalizeTodoListID(listID)
	items := s.lists[key]
	idx := findTodoIndex(items, id, textQuery)
	if idx < 0 {
		return nil, errors.New("nie znaleziono zadania")
	}

	items[idx].Text = newText
	s.lists[key] = items

	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	res := items[idx]
	return &res, nil
}

func (s *todoStore) Delete(listID, id, textQuery string) (*todoItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.loadLocked()
	key := normalizeTodoListID(listID)
	items := s.lists[key]
	idx := findTodoIndex(items, id, textQuery)
	if idx < 0 {
		return nil, errors.New("nie znaleziono zadania")
	}

	removed := items[idx]
	s.lists[key] = append(items[:idx], items[idx+1:]...)

	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return &removed, nil
}

func (s *todoStore) ClearCompleted(listID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_ = s.loadLocked()
	key := normalizeTodoListID(listID)
	items := s.lists[key]

	kept := make([]todoItem, 0, len(items))
	removedCount := 0
	for _, it := range items {
		if it.Checked {
			removedCount++
			continue
		}
		kept = append(kept, it)
	}

	s.lists[key] = kept
	if err := s.saveLocked(); err != nil {
		return 0, err
	}
	return removedCount, nil
}

func (a *application) getTodoStore() *todoStore {
	if a.todos == nil {
		a.todos = newTodoStore(a.configPath)
	}
	return a.todos
}

func (a *application) handleGetTodosRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
		return
	}

	listID := normalizeTodoListID(r.URL.Query().Get("id"))
	filter := r.URL.Query().Get("filter")
	items := a.getTodoStore().List(listID, filter)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":    listID,
		"items": items,
	})
}

func (a *application) handlePutTodosRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
		return
	}

	listID := normalizeTodoListID(r.URL.Query().Get("id"))

	var payload struct {
		Items []todoItem `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}

	saved, err := a.getTodoStore().Replace(listID, payload.Items)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to save todos: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":    listID,
		"items": saved,
	})
}
