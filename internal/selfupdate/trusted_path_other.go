//go:build !linux

package selfupdate

import "errors"

func TrustedDirectory(string) error { return errors.New("requires Linux") }
func TrustedFile(string) error      { return errors.New("requires Linux") }
