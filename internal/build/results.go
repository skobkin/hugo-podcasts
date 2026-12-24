package build

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// The results of a profile are catalog.json, inventory.json, feeds.json, feeds and
// public. They are removed or replaced only under the lock of the profile. The
// inventory is installed last, so it exists only if everything else is complete.

const (
	lockSuffix = ".lock"
	lockPoll   = 50 * time.Millisecond
)

// lockProfile waits until no other process works on the results of the profile.
// The operating system releases the lock if the process dies. The empty lock
// file stays, because removing it would let two processes lock different files.
func (o *Options) lockProfile() (unlock func(), err error) {
	name := o.profileDir() + lockSuffix
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return nil, err
	}
	for waiting := false; ; waiting = true {
		lock, err := tryLock(name)
		if err != nil {
			return nil, fmt.Errorf("cannot lock the %s results: %w", o.Profile(), err)
		}
		if lock != nil {
			return func() { lock.Close() }, nil
		}
		if !waiting {
			fmt.Fprintf(o.Log, "waiting for another command to finish with the %s results\n", o.Profile())
		}
		time.Sleep(lockPoll)
	}
}

// cleanUp removes the previous prepared files and whatever an interrupted
// run has left. The caller holds the lock, so nobody uses these files.
func cleanUp(profile string) error {
	if err := removePrepared(profile); err != nil {
		return err
	}
	public, previous := filepath.Join(profile, publicDir), filepath.Join(profile, previousDir)
	if exists(previous) && !exists(public) {
		if err := os.Rename(previous, public); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(previous); err != nil {
		return err
	}
	return cleanUpRuns(profile)
}

func cleanUpRuns(profile string) error {
	entries, err := os.ReadDir(profile)
	if err != nil {
		return err
	}
	for _, e := range entries {
		// The pattern covers the name only: the path may contain brackets.
		if ok, err := filepath.Match(runTemp, e.Name()); err != nil {
			return err
		} else if ok {
			// A Hugo process that outlived its parent may still write here. That
			// harms nobody, and the next run tries again.
			_ = os.RemoveAll(filepath.Join(profile, e.Name()))
		}
	}
	return nil
}

func removePrepared(dir string) error {
	for _, name := range []string{inventoryFile, catalogFile, manifestFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(dir, feedsDir))
}

// install moves complete results from the directory of a run to the profile. If
// a step fails, the previous site is put back. There is no portable way to swap
// two directories, so public is missing for a moment; if the process dies right
// then, cleanUp restores it.
func install(dir, profile string) (err error) {
	next, public, previous := filepath.Join(dir, publicDir), filepath.Join(profile, publicDir), filepath.Join(profile, previousDir)
	if exists(next) {
		if exists(public) {
			if err := os.Rename(public, previous); err != nil {
				return err
			}
			defer func() {
				if err != nil {
					err = errors.Join(err, os.Rename(previous, public))
				} else {
					_ = os.RemoveAll(previous) // otherwise cleanUp does it
				}
			}()
		}
		if err := os.Rename(next, public); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, os.Rename(public, next))
			}
		}()
	}
	for _, name := range []string{feedsDir, manifestFile, catalogFile, inventoryFile} {
		if name == feedsDir && !exists(filepath.Join(dir, name)) {
			continue // a site without shows
		}
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(profile, name)); err != nil {
			return errors.Join(err, removePrepared(profile))
		}
	}
	return nil
}
