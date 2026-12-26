//go:build !unix

package kernels

import "os"

type cacheOwner struct{}

func cacheOwnerFor(string) (cacheOwner, error)                  { return cacheOwner{}, nil }
func (cacheOwner) mkdirAll(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) }
func (cacheOwner) prepareLock(string) error                     { return nil }
func (cacheOwner) apply(*os.File) error                         { return nil }
