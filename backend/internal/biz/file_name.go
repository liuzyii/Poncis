package biz

import "strings"

// ValidPageName is the single physical filename rule shared by page creation and asset upload:
// non-blank, at most 255 bytes, not "." or "..", and no path separator, NUL, CR or LF. It only
// validates and never rewrites the name.
func ValidPageName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 255 && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00\r\n")
}

// FileDisplayName initializes a user-facing name from a physical filename.
// A leading-dot filename has no extension to remove.
func FileDisplayName(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && dot < len(name)-1 {
		return name[:dot]
	}
	return name
}
