package biz

import (
	"strings"
	"testing"
)

func TestValidPageNameIsTheSinglePhysicalFilenameRule(t *testing.T) {
	for _, name := range []string{
		"page.jpg",
		" page.jpg ",
		"说明.txt",
		"trailing.",
		strings.Repeat("a", 255),
		strings.Repeat("中", 85),
	} {
		if !ValidPageName(name) {
			t.Fatalf("valid physical filename rejected: %q", name)
		}
	}
	for _, name := range []string{
		"",
		" ",
		"\t\r\n",
		strings.Repeat("a", 256),
		strings.Repeat("中", 86),
		".",
		"..",
		"folder/page.jpg",
		`folder\page.jpg`,
		"page\x00.jpg",
		"page\r.jpg",
		"page\n.jpg",
	} {
		if ValidPageName(name) {
			t.Fatalf("invalid physical filename accepted: %q", name)
		}
	}
}

func TestFileDisplayNameInitializesWithoutChangingPhysicalName(t *testing.T) {
	for _, row := range []struct{ name, want string }{
		{"01.jpg", "01"},
		{"1.page.JPG", "1.page"},
		{"说明.txt", "说明"},
		{"archive.tar.gz", "archive.tar"},
		{"folder.jpg", "folder"},
		{".env", ".env"},
		{"trailing.", "trailing."},
		{"extensionless", "extensionless"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := FileDisplayName(row.name); got != row.want {
				t.Fatalf("display name = %q, want %q", got, row.want)
			}
		})
	}
}
