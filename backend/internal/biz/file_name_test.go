package biz

import "testing"

func TestFileDisplayNameInitializesWithoutChangingPhysicalName(t *testing.T) {
	for _, row := range []struct{ name, kind, want string }{
		{"01.jpg", "image", "01"},
		{"1.page.JPG", "image", "1.page"},
		{"说明.txt", "text", "说明"},
		{"archive.tar.gz", "attachment", "archive.tar"},
		{"folder.jpg", "folder", "folder.jpg"},
		{".env", "attachment", ".env"},
		{"trailing.", "image", "trailing."},
		{"extensionless", "text", "extensionless"},
	} {
		t.Run(row.name+row.kind, func(t *testing.T) {
			if got := FileDisplayName(row.name, row.kind); got != row.want {
				t.Fatalf("display name = %q, want %q", got, row.want)
			}
		})
	}
}
