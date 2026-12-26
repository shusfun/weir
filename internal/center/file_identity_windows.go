//go:build windows

package center

import "os"

func platformOwnerOf(os.FileInfo) (int, int, bool) { return 0, 0, false }
func platformChownFile(string, int, int) error     { return nil }

func defaultIsRoot() bool { return false }
