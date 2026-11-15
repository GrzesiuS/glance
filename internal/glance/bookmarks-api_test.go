package glance

import (
	"strings"
	"testing"
)

func TestBookmarksAPIYAML(t *testing.T) {
	sampleYAML := `pages:
  - name: Test
    columns:
      - size: full
        widgets:
          - type: bookmarks
            groups:
              # Grupa 1
              - title: Grupa 1
                links:
                  - title: Link 1
                    url: https://link1.com
                    icon: https://old-icon.svg
                  - title: Link Do Usuniecia
                    url: https://delete.me
`

	// 1. Test adding to existing group
	updated, err := addBookmarkToYAML([]byte(sampleYAML), "Grupa 1", "Link 2", "https://link2.com", "https://icon.png")
	if err != nil {
		t.Fatalf("unexpected error adding: %v", err)
	}

	resultStr := string(updated)
	if !strings.Contains(resultStr, "Link 2") {
		t.Errorf("expected result to contain 'Link 2', got:\n%s", resultStr)
	}
	if !strings.Contains(resultStr, "# Grupa 1") {
		t.Errorf("expected comments to be preserved, got:\n%s", resultStr)
	}

	// 2. Test editing existing bookmark in same group
	edited, err := editBookmarkInYAML(updated, "Grupa 1", "Link 1", "https://link1.com", "Grupa 1", "Link 1 Zmieniony", "https://nowy-link1.com", "https://new-icon.svg")
	if err != nil {
		t.Fatalf("unexpected error editing: %v", err)
	}
	editedStr := string(edited)
	if !strings.Contains(editedStr, "Link 1 Zmieniony") {
		t.Errorf("expected edited title, got:\n%s", editedStr)
	}
	if !strings.Contains(editedStr, "https://nowy-link1.com") {
		t.Errorf("expected edited url, got:\n%s", editedStr)
	}
	if !strings.Contains(editedStr, "https://new-icon.svg") {
		t.Errorf("expected edited icon, got:\n%s", editedStr)
	}
	if strings.Contains(editedStr, "https://old-icon.svg") {
		t.Errorf("old icon should be replaced, got:\n%s", editedStr)
	}

	// 3. Test editing and moving to another group
	moved, err := editBookmarkInYAML(edited, "Grupa 1", "Link 1 Zmieniony", "", "Druga Grupa", "Link Przeniesiony", "https://przeniesiony.com", "")
	if err != nil {
		t.Fatalf("unexpected error moving group: %v", err)
	}
	movedStr := string(moved)
	if !strings.Contains(movedStr, "Druga Grupa") {
		t.Errorf("expected new group 'Druga Grupa', got:\n%s", movedStr)
	}
	if !strings.Contains(movedStr, "Link Przeniesiony") {
		t.Errorf("expected 'Link Przeniesiony', got:\n%s", movedStr)
	}

	// 4. Test deleting bookmark
	deleted, err := deleteBookmarkInYAML(moved, "Grupa 1", "Link Do Usuniecia", "")
	if err != nil {
		t.Fatalf("unexpected error deleting: %v", err)
	}
	deletedStr := string(deleted)
	if strings.Contains(deletedStr, "Link Do Usuniecia") {
		t.Errorf("expected 'Link Do Usuniecia' to be deleted, got:\n%s", deletedStr)
	}
}

func TestCustomIconField(t *testing.T) {
	// 1. Full URL
	icon1 := newCustomIconField("https://example.com/icon.svg")
	if string(icon1.URL) != "https://example.com/icon.svg" {
		t.Errorf("expected URL as is, got %s", icon1.URL)
	}

	// 2. Local icon name with extension
	icon2 := newCustomIconField("router.svg")
	if string(icon2.URL) != "/assets/icons/router.svg" {
		t.Errorf("expected /assets/icons/router.svg, got %s", icon2.URL)
	}

	// 3. Local icon name without extension
	icon3 := newCustomIconField("synology")
	if !strings.HasPrefix(string(icon3.URL), "/assets/icons/synology") {
		t.Errorf("expected /assets/icons/synology..., got %s", icon3.URL)
	}

	// 4. local: prefix
	icon4 := newCustomIconField("local:proxmox")
	if !strings.HasPrefix(string(icon4.URL), "/assets/icons/proxmox") {
		t.Errorf("expected /assets/icons/proxmox..., got %s", icon4.URL)
	}

	// 5. custom: prefix
	icon5 := newCustomIconField("custom:switch.png")
	if string(icon5.URL) != "/assets/icons/switch.png" {
		t.Errorf("expected /assets/icons/switch.png, got %s", icon5.URL)
	}
}
