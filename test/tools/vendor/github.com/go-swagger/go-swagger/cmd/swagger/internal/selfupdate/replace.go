// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package selfupdate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const (
	oldSuffix   = ".old"
	renameRetry = 500 * time.Millisecond
)

// Replace writes binary in place of the executable file exe.
//
// It writes binary to a temporary file in the directory of exe, with the mode of exe, then renames it over exe.
//
// Windows refuses to overwrite or delete a running executable, but allows to rename it. On Windows, Replace first
// renames exe to exe.old, then moves the new file in. It renames exe.old back if the move fails. The exe.old file
// stays until the old process exits: [RemoveOld] deletes it.
func Replace(exe string, binary []byte) error {
	return replace(exe, binary, runtime.GOOS == "windows")
}

// RemoveOld deletes the exe.old file that [Replace] leaves on Windows. It ignores a missing file.
func RemoveOld(exe string) error {
	err := os.Remove(exe + oldSuffix)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return nil
}

func replace(exe string, binary []byte, moveAside bool) (err error) {
	info, err := os.Stat(exe)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(exe), "."+filepath.Base(exe)+".update-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err = tmp.Write(binary); err != nil {
		_ = tmp.Close()

		return err
	}

	if err = tmp.Close(); err != nil {
		return err
	}

	if err = os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		return err
	}

	if !moveAside {
		return os.Rename(tmpName, exe)
	}

	old := exe + oldSuffix
	if err = RemoveOld(exe); err != nil {
		return fmt.Errorf("cannot remove %s left by a previous update: %w", old, err)
	}

	if err = os.Rename(exe, old); err != nil {
		return err
	}

	if err = os.Rename(tmpName, exe); err != nil {
		// an antivirus may hold a fresh file for a moment
		time.Sleep(renameRetry)
		err = os.Rename(tmpName, exe)
	}

	if err != nil {
		if restoreErr := os.Rename(old, exe); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("cannot restore %s from %s: %w", exe, old, restoreErr))
		}

		return err
	}

	return nil
}
