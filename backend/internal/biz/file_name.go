package biz

import "strings"

// FileDisplayName initializes a user-facing name from a physical filename.
// A folder and a leading-dot filename do not have an extension to remove.
func FileDisplayName(name, kind string) string {
	if kind == "folder" {
		return name
	}
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && dot < len(name)-1 {
		return name[:dot]
	}
	return name
}
