package glance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

var configWriteMu sync.Mutex

type addBookmarkRequest struct {
	Group string `json:"group"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Icon  string `json:"icon"`
}

type editBookmarkRequest struct {
	OriginalGroup string `json:"originalGroup"`
	OriginalTitle string `json:"originalTitle"`
	OriginalURL   string `json:"originalURL"`
	Group         string `json:"group"`
	Title         string `json:"title"`
	URL           string `json:"url"`
	Icon          string `json:"icon"`
}

type deleteBookmarkRequest struct {
	Group string `json:"group"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

func (a *application) handleAddBookmarkRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req addBookmarkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Błąd parsowania JSON: %v", err), http.StatusBadRequest)
		return
	}

	req.Title = strings.TrimSpace(req.Title)
	req.URL = strings.TrimSpace(req.URL)
	req.Group = strings.TrimSpace(req.Group)
	req.Icon = strings.TrimSpace(req.Icon)

	if req.Title == "" || req.URL == "" {
		http.Error(w, "Tytuł i adres URL są wymagane", http.StatusBadRequest)
		return
	}

	if req.Group == "" {
		req.Group = "Bookmarks"
	}

	configWriteMu.Lock()
	defer configWriteMu.Unlock()

	targetConfigFile := a.configPath
	if targetConfigFile == "" {
		targetConfigFile = "glance.yml"
	}

	content, err := os.ReadFile(targetConfigFile)
	if err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się odczytać pliku konfiguracyjnego (%s): %v", targetConfigFile, err), http.StatusInternalServerError)
		return
	}

	newContent, updatedFile, err := addBookmarkToFileOrIncludes(targetConfigFile, content, req.Group, req.Title, req.URL, req.Icon)
	if err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się zaktualizować konfiguracji: %v", err), http.StatusInternalServerError)
		return
	}

	if err := os.WriteFile(updatedFile, newContent, 0666); err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się zapisać pliku konfiguracyjnego (%s): %v", updatedFile, err), http.StatusInternalServerError)
		return
	}

	if err := a.reloadPagesFromDisk(); err != nil {
		log.Printf("Błąd natychmiastowego przeładowania stron po dodaniu zakładki: %v", err)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"message": "Zakładka została dodana pomyślnie",
		"file":    updatedFile,
	})
}

func (a *application) handleEditBookmarkRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req editBookmarkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Błąd parsowania JSON: %v", err), http.StatusBadRequest)
		return
	}

	req.OriginalGroup = strings.TrimSpace(req.OriginalGroup)
	req.OriginalTitle = strings.TrimSpace(req.OriginalTitle)
	req.OriginalURL = strings.TrimSpace(req.OriginalURL)
	req.Group = strings.TrimSpace(req.Group)
	req.Title = strings.TrimSpace(req.Title)
	req.URL = strings.TrimSpace(req.URL)
	req.Icon = strings.TrimSpace(req.Icon)

	if req.OriginalTitle == "" || req.Title == "" || req.URL == "" {
		http.Error(w, "Oryginalny tytuł, nowy tytuł i adres URL są wymagane", http.StatusBadRequest)
		return
	}

	if req.Group == "" {
		req.Group = req.OriginalGroup
	}
	if req.Group == "" {
		req.Group = "Bookmarks"
	}

	configWriteMu.Lock()
	defer configWriteMu.Unlock()

	targetConfigFile := a.configPath
	if targetConfigFile == "" {
		targetConfigFile = "glance.yml"
	}

	content, err := os.ReadFile(targetConfigFile)
	if err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się odczytać pliku konfiguracyjnego (%s): %v", targetConfigFile, err), http.StatusInternalServerError)
		return
	}

	newContent, updatedFile, err := editBookmarkInFileOrIncludes(targetConfigFile, content, req.OriginalGroup, req.OriginalTitle, req.OriginalURL, req.Group, req.Title, req.URL, req.Icon)
	if err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się zaktualizować zakładki: %v", err), http.StatusInternalServerError)
		return
	}

	if err := os.WriteFile(updatedFile, newContent, 0666); err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się zapisać pliku konfiguracyjnego (%s): %v", updatedFile, err), http.StatusInternalServerError)
		return
	}

	if err := a.reloadPagesFromDisk(); err != nil {
		log.Printf("Błąd natychmiastowego przeładowania stron po edycji zakładki: %v", err)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"message": "Zakładka została zaktualizowana pomyślnie",
		"file":    updatedFile,
	})
}

func (a *application) handleDeleteBookmarkRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req deleteBookmarkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Błąd parsowania JSON: %v", err), http.StatusBadRequest)
		return
	}

	req.Group = strings.TrimSpace(req.Group)
	req.Title = strings.TrimSpace(req.Title)
	req.URL = strings.TrimSpace(req.URL)

	if req.Title == "" {
		http.Error(w, "Tytuł usuwanej zakładki jest wymagany", http.StatusBadRequest)
		return
	}

	configWriteMu.Lock()
	defer configWriteMu.Unlock()

	targetConfigFile := a.configPath
	if targetConfigFile == "" {
		targetConfigFile = "glance.yml"
	}

	content, err := os.ReadFile(targetConfigFile)
	if err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się odczytać pliku konfiguracyjnego (%s): %v", targetConfigFile, err), http.StatusInternalServerError)
		return
	}

	newContent, updatedFile, err := deleteBookmarkInFileOrIncludes(targetConfigFile, content, req.Group, req.Title, req.URL)
	if err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się usunąć zakładki: %v", err), http.StatusInternalServerError)
		return
	}

	if err := os.WriteFile(updatedFile, newContent, 0666); err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się zapisać pliku konfiguracyjnego (%s): %v", updatedFile, err), http.StatusInternalServerError)
		return
	}

	if err := a.reloadPagesFromDisk(); err != nil {
		log.Printf("Błąd natychmiastowego przeładowania stron po usunięciu zakładki: %v", err)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"message": "Zakładka została usunięta",
		"file":    updatedFile,
	})
}

type localIconInfo struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (a *application) handleListIconsRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
		return
	}

	dirs := []string{"/app/assets/icons", "assets/icons"}
	seen := make(map[string]bool)
	icons := []localIconInfo{}

	validExts := map[string]bool{
		".svg": true, ".png": true, ".webp": true, ".ico": true, ".jpg": true, ".jpeg": true,
	}

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if validExts[ext] && !seen[e.Name()] {
				seen[e.Name()] = true
				icons = append(icons, localIconInfo{
					Name: e.Name(),
					URL:  "/assets/icons/" + e.Name(),
				})
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(icons)
}

func (a *application) handleUploadIconRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	if err := r.ParseMultipartForm(5 << 20); err != nil {
		http.Error(w, "Plik jest zbyt duży (maks. 5MB)", http.StatusBadRequest)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "Nie przesłano pliku ikony ('file')", http.StatusBadRequest)
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	validExts := map[string]bool{
		".svg": true, ".png": true, ".webp": true, ".ico": true, ".jpg": true, ".jpeg": true,
	}
	if !validExts[ext] {
		http.Error(w, "Niedozwolony format pliku. Obsługiwane: .svg, .png, .webp, .ico, .jpg", http.StatusBadRequest)
		return
	}

	safeBase := strings.TrimSuffix(header.Filename, ext)
	safeBase = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, safeBase)
	safeBase = strings.Trim(safeBase, "-")
	if safeBase == "" {
		safeBase = "icon"
	}
	safeFilename := safeBase + ext

	targetDir := "/app/assets/icons"
	if _, err := os.Stat("/app/assets"); err != nil {
		targetDir = "assets/icons"
	}
	_ = os.MkdirAll(targetDir, 0777)

	destPath := filepath.Join(targetDir, safeFilename)
	destFile, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0666)
	if err != nil {
		http.Error(w, fmt.Sprintf("Nie udało się zapisać pliku ikony: %v", err), http.StatusInternalServerError)
		return
	}
	defer destFile.Close()

	if _, err := io.Copy(destFile, file); err != nil {
		http.Error(w, fmt.Sprintf("Błąd podczas zapisywania ikony: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"name":    safeFilename,
		"url":     "/assets/icons/" + safeFilename,
	})
}

func addBookmarkToFileOrIncludes(mainPath string, mainContent []byte, group, title, url, icon string) ([]byte, string, error) {
	newContent, err := addBookmarkToYAML(mainContent, group, title, url, icon)
	if err == nil {
		return newContent, mainPath, nil
	}

	includes := findIncludedFiles(mainContent)
	mainDir := filepath.Dir(mainPath)
	for _, inc := range includes {
		incPath := inc
		if !filepath.IsAbs(incPath) {
			incPath = filepath.Join(mainDir, incPath)
		}

		incContent, readErr := os.ReadFile(incPath)
		if readErr != nil {
			continue
		}

		updatedInc, updateErr := addBookmarkToYAML(incContent, group, title, url, icon)
		if updateErr == nil {
			return updatedInc, incPath, nil
		}
	}

	return nil, "", fmt.Errorf("nie znaleziono widgetu 'bookmarks' w konfiguracji: %w", err)
}

func editBookmarkInFileOrIncludes(mainPath string, mainContent []byte, origGroup, origTitle, origURL, newGroup, newTitle, newURL, newIcon string) ([]byte, string, error) {
	newContent, err := editBookmarkInYAML(mainContent, origGroup, origTitle, origURL, newGroup, newTitle, newURL, newIcon)
	if err == nil {
		return newContent, mainPath, nil
	}

	includes := findIncludedFiles(mainContent)
	mainDir := filepath.Dir(mainPath)
	for _, inc := range includes {
		incPath := inc
		if !filepath.IsAbs(incPath) {
			incPath = filepath.Join(mainDir, incPath)
		}

		incContent, readErr := os.ReadFile(incPath)
		if readErr != nil {
			continue
		}

		updatedInc, updateErr := editBookmarkInYAML(incContent, origGroup, origTitle, origURL, newGroup, newTitle, newURL, newIcon)
		if updateErr == nil {
			return updatedInc, incPath, nil
		}
	}

	return nil, "", fmt.Errorf("nie znaleziono edytowanej zakładki w konfiguracji: %w", err)
}

func deleteBookmarkInFileOrIncludes(mainPath string, mainContent []byte, group, title, url string) ([]byte, string, error) {
	newContent, err := deleteBookmarkInYAML(mainContent, group, title, url)
	if err == nil {
		return newContent, mainPath, nil
	}

	includes := findIncludedFiles(mainContent)
	mainDir := filepath.Dir(mainPath)
	for _, inc := range includes {
		incPath := inc
		if !filepath.IsAbs(incPath) {
			incPath = filepath.Join(mainDir, incPath)
		}

		incContent, readErr := os.ReadFile(incPath)
		if readErr != nil {
			continue
		}

		updatedInc, updateErr := deleteBookmarkInYAML(incContent, group, title, url)
		if updateErr == nil {
			return updatedInc, incPath, nil
		}
	}

	return nil, "", fmt.Errorf("nie znaleziono usuwanej zakładki w konfiguracji: %w", err)
}

func findIncludedFiles(content []byte) []string {
	var files []string
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return files
	}

	var walk func(node *yaml.Node)
	walk = func(node *yaml.Node) {
		if node == nil {
			return
		}
		if node.Kind == yaml.MappingNode {
			for i := 0; i < len(node.Content); i += 2 {
				key := node.Content[i].Value
				val := node.Content[i+1].Value
				if key == "$include" && val != "" {
					files = append(files, val)
				}
			}
		}
		for _, child := range node.Content {
			walk(child)
		}
	}
	walk(&doc)
	return files
}

func findBookmarksWidget(node *yaml.Node) *yaml.Node {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == "type" && node.Content[i+1].Value == "bookmarks" {
				return node
			}
		}
	}
	for _, child := range node.Content {
		if found := findBookmarksWidget(child); found != nil {
			return found
		}
	}
	return nil
}

func addBookmarkToYAML(content []byte, targetGroup, title, linkURL, iconURL string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("unmarshal yaml: %w", err)
	}

	widget := findBookmarksWidget(&doc)
	if widget == nil {
		return nil, fmt.Errorf("bookmarks widget not found")
	}

	var groupsNode *yaml.Node
	for i := 0; i < len(widget.Content); i += 2 {
		if widget.Content[i].Value == "groups" {
			groupsNode = widget.Content[i+1]
			break
		}
	}

	if groupsNode == nil {
		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: "groups"}
		groupsNode = &yaml.Node{Kind: yaml.SequenceNode}
		widget.Content = append(widget.Content, keyNode, groupsNode)
	}

	var targetGroupNode *yaml.Node
	for _, group := range groupsNode.Content {
		if group.Kind == yaml.MappingNode {
			for i := 0; i < len(group.Content); i += 2 {
				if group.Content[i].Value == "title" && strings.EqualFold(group.Content[i+1].Value, targetGroup) {
					targetGroupNode = group
					break
				}
			}
		}
		if targetGroupNode != nil {
			break
		}
	}

	if targetGroupNode == nil {
		targetGroupNode = &yaml.Node{
			Kind: yaml.MappingNode,
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Value: "title"},
				{Kind: yaml.ScalarNode, Value: targetGroup},
				{Kind: yaml.ScalarNode, Value: "links"},
				{Kind: yaml.SequenceNode},
			},
		}
		groupsNode.Content = append(groupsNode.Content, targetGroupNode)
	}

	var linksNode *yaml.Node
	for i := 0; i < len(targetGroupNode.Content); i += 2 {
		if targetGroupNode.Content[i].Value == "links" {
			linksNode = targetGroupNode.Content[i+1]
			break
		}
	}

	if linksNode == nil {
		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: "links"}
		linksNode = &yaml.Node{Kind: yaml.SequenceNode}
		targetGroupNode.Content = append(targetGroupNode.Content, keyNode, linksNode)
	}

	linkContent := []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "title"},
		{Kind: yaml.ScalarNode, Value: title},
		{Kind: yaml.ScalarNode, Value: "url"},
		{Kind: yaml.ScalarNode, Value: linkURL},
	}
	if iconURL != "" {
		linkContent = append(linkContent,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "icon"},
			&yaml.Node{Kind: yaml.ScalarNode, Value: iconURL},
		)
	}

	newLink := &yaml.Node{
		Kind:    yaml.MappingNode,
		Content: linkContent,
	}

	linksNode.Content = append(linksNode.Content, newLink)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()

	return buf.Bytes(), nil
}

func editBookmarkInYAML(content []byte, origGroup, origTitle, origURL, newGroup, newTitle, newURL, newIcon string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("unmarshal yaml: %w", err)
	}

	widget := findBookmarksWidget(&doc)
	if widget == nil {
		return nil, fmt.Errorf("bookmarks widget not found")
	}

	var groupsNode *yaml.Node
	for i := 0; i < len(widget.Content); i += 2 {
		if widget.Content[i].Value == "groups" {
			groupsNode = widget.Content[i+1]
			break
		}
	}

	if groupsNode == nil {
		return nil, fmt.Errorf("groups not found in bookmarks widget")
	}

	// Znajdź grupę oryginalną i link
	var origGroupNode *yaml.Node
	var origLinksNode *yaml.Node
	var linkIdx = -1

	for _, group := range groupsNode.Content {
		if group.Kind != yaml.MappingNode {
			continue
		}
		groupTitle := ""
		var currentLinks *yaml.Node
		for i := 0; i < len(group.Content); i += 2 {
			if group.Content[i].Value == "title" {
				groupTitle = group.Content[i+1].Value
			} else if group.Content[i].Value == "links" {
				currentLinks = group.Content[i+1]
			}
		}

		if origGroup == "" || strings.EqualFold(groupTitle, origGroup) {
			if currentLinks != nil && currentLinks.Kind == yaml.SequenceNode {
				for idx, link := range currentLinks.Content {
					if link.Kind != yaml.MappingNode {
						continue
					}
					var lTitle, lURL string
					for k := 0; k < len(link.Content); k += 2 {
						if link.Content[k].Value == "title" {
							lTitle = link.Content[k+1].Value
						} else if link.Content[k].Value == "url" {
							lURL = link.Content[k+1].Value
						}
					}
					if lTitle == origTitle && (origURL == "" || lURL == origURL) {
						origGroupNode = group
						origLinksNode = currentLinks
						linkIdx = idx
						break
					}
				}
			}
		}
		if linkIdx != -1 {
			break
		}
	}

	if linkIdx == -1 {
		return nil, fmt.Errorf("nie znaleziono zakładki o tytule '%s'", origTitle)
	}

	targetLink := origLinksNode.Content[linkIdx]

	// Aktualizuj właściwości zakładki
	updateLinkProperties(targetLink, newTitle, newURL, newIcon)

	// Sprawdź czy grupa uległa zmianie
	origGroupTitle := ""
	for i := 0; i < len(origGroupNode.Content); i += 2 {
		if origGroupNode.Content[i].Value == "title" {
			origGroupTitle = origGroupNode.Content[i+1].Value
			break
		}
	}

	if !strings.EqualFold(origGroupTitle, newGroup) && newGroup != "" {
		// Usuń link ze starej grupy
		origLinksNode.Content = append(origLinksNode.Content[:linkIdx], origLinksNode.Content[linkIdx+1:]...)

		// Znajdź lub utwórz nową grupę
		var newGroupNode *yaml.Node
		for _, group := range groupsNode.Content {
			if group.Kind == yaml.MappingNode {
				for i := 0; i < len(group.Content); i += 2 {
					if group.Content[i].Value == "title" && strings.EqualFold(group.Content[i+1].Value, newGroup) {
						newGroupNode = group
						break
					}
				}
			}
			if newGroupNode != nil {
				break
			}
		}

		if newGroupNode == nil {
			newGroupNode = &yaml.Node{
				Kind: yaml.MappingNode,
				Content: []*yaml.Node{
					{Kind: yaml.ScalarNode, Value: "title"},
					{Kind: yaml.ScalarNode, Value: newGroup},
					{Kind: yaml.ScalarNode, Value: "links"},
					{Kind: yaml.SequenceNode},
				},
			}
			groupsNode.Content = append(groupsNode.Content, newGroupNode)
		}

		var newLinksNode *yaml.Node
		for i := 0; i < len(newGroupNode.Content); i += 2 {
			if newGroupNode.Content[i].Value == "links" {
				newLinksNode = newGroupNode.Content[i+1]
				break
			}
		}
		if newLinksNode == nil {
			keyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: "links"}
			newLinksNode = &yaml.Node{Kind: yaml.SequenceNode}
			newGroupNode.Content = append(newGroupNode.Content, keyNode, newLinksNode)
		}

		newLinksNode.Content = append(newLinksNode.Content, targetLink)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()

	return buf.Bytes(), nil
}

func deleteBookmarkInYAML(content []byte, groupTitle, title, url string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("unmarshal yaml: %w", err)
	}

	widget := findBookmarksWidget(&doc)
	if widget == nil {
		return nil, fmt.Errorf("bookmarks widget not found")
	}

	var groupsNode *yaml.Node
	for i := 0; i < len(widget.Content); i += 2 {
		if widget.Content[i].Value == "groups" {
			groupsNode = widget.Content[i+1]
			break
		}
	}

	if groupsNode == nil {
		return nil, fmt.Errorf("groups not found in bookmarks widget")
	}

	var targetLinksNode *yaml.Node
	var linkIdx = -1

	for _, group := range groupsNode.Content {
		if group.Kind != yaml.MappingNode {
			continue
		}
		gTitle := ""
		var currentLinks *yaml.Node
		for i := 0; i < len(group.Content); i += 2 {
			if group.Content[i].Value == "title" {
				gTitle = group.Content[i+1].Value
			} else if group.Content[i].Value == "links" {
				currentLinks = group.Content[i+1]
			}
		}

		if groupTitle == "" || strings.EqualFold(gTitle, groupTitle) {
			if currentLinks != nil && currentLinks.Kind == yaml.SequenceNode {
				for idx, link := range currentLinks.Content {
					if link.Kind != yaml.MappingNode {
						continue
					}
					var lTitle, lURL string
					for k := 0; k < len(link.Content); k += 2 {
						if link.Content[k].Value == "title" {
							lTitle = link.Content[k+1].Value
						} else if link.Content[k].Value == "url" {
							lURL = link.Content[k+1].Value
						}
					}
					if lTitle == title && (url == "" || lURL == url) {
						targetLinksNode = currentLinks
						linkIdx = idx
						break
					}
				}
			}
		}
		if linkIdx != -1 {
			break
		}
	}

	if linkIdx == -1 {
		return nil, fmt.Errorf("nie znaleziono zakładki o tytule '%s'", title)
	}

	targetLinksNode.Content = append(targetLinksNode.Content[:linkIdx], targetLinksNode.Content[linkIdx+1:]...)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	_ = enc.Close()

	return buf.Bytes(), nil
}

func updateLinkProperties(linkNode *yaml.Node, newTitle, newURL, newIcon string) {
	if linkNode.Kind != yaml.MappingNode {
		return
	}

	titleFound := false
	urlFound := false
	iconIdx := -1

	for i := 0; i < len(linkNode.Content); i += 2 {
		key := linkNode.Content[i].Value
		switch key {
		case "title":
			linkNode.Content[i+1].Value = newTitle
			titleFound = true
		case "url":
			linkNode.Content[i+1].Value = newURL
			urlFound = true
		case "icon":
			iconIdx = i
		}
	}

	if !titleFound {
		linkNode.Content = append(linkNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "title"},
			&yaml.Node{Kind: yaml.ScalarNode, Value: newTitle},
		)
	}

	if !urlFound {
		linkNode.Content = append(linkNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "url"},
			&yaml.Node{Kind: yaml.ScalarNode, Value: newURL},
		)
	}

	if newIcon != "" {
		if iconIdx != -1 {
			linkNode.Content[iconIdx+1].Value = newIcon
		} else {
			linkNode.Content = append(linkNode.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Value: "icon"},
				&yaml.Node{Kind: yaml.ScalarNode, Value: newIcon},
			)
		}
	} else if iconIdx != -1 {
		// Usuń klucz i wartość icon
		linkNode.Content = append(linkNode.Content[:iconIdx], linkNode.Content[iconIdx+2:]...)
	}
}
