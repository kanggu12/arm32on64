package backup

import (
	"archive/tar"
	"bufio"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// Android's own backup of an app, as `adb backup` gives it: four lines of text (the magic, the version, whether it is
// compressed, and how it is encrypted), then a tar, compressed with zlib. In the tar each file is at
// apps/<package>/<area>/<path>, with the areas of Areas and a few more: the APK, the expansion files, and the storage
// that is there before the phone is unlocked.

// timeZero is the time of a folder that only says that it is empty.
var timeZero = time.UnixMilli(0)

// ErrNoBackup is an answer without a backup: the person did not allow it, or the time to was over.
var ErrNoBackup = errors.New("the phone gave no backup")

// ErrSealed is a backup with another password than Password.
var ErrSealed = errors.New("the backup is sealed with another password")

// FromAndroid writes the data in Android's backup of an app, and the expansion files in it when obb is set. It returns how
// many entries the app had, without which Android left it out, and the areas that a restore has no place for. whole tells
// which areas the app lets Android back up without an exception.
func (w *Writer) FromAndroid(r io.Reader, pkg string, obb bool, whole func(area string) bool, done func(int64)) (entries int, left []string, err error) {
	in := bufio.NewReaderSize(r, 1<<16)
	var head [4]string
	for i := range head {
		line, err := in.ReadString('\n')
		if err != nil {
			// Nothing at all, or less than the beginning of one.
			return 0, nil, ErrNoBackup
		}
		head[i] = strings.TrimSpace(line)
		if i == 0 && head[0] != "ANDROID BACKUP" {
			return 0, nil, fmt.Errorf("%w, but %q", ErrNoBackup, head[0])
		}
	}
	var plain io.Reader = in
	if head[3] != "none" {
		if head[3] != "AES-256" {
			return 0, nil, fmt.Errorf("the backup is sealed in a way this arm32on64 does not know (%q)", head[3])
		}
		var more [sealedHead]string
		for i := range more {
			line, err := in.ReadString('\n')
			if err != nil {
				return 0, nil, errCut
			}
			more[i] = strings.TrimSpace(line)
		}
		if plain, err = unseal(in, more, Password); err != nil {
			return 0, nil, err
		}
	}
	if head[2] == "1" {
		z, err := zlib.NewReader(plain)
		if err != nil {
			return 0, nil, errCut
		}
		defer z.Close()
		plain = z
	}
	t := tar.NewReader(plain)
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return entries, left, cutShort(err)
		}
		rest, ok := strings.CutPrefix(h.Name, "apps/"+pkg+"/")
		if !ok {
			continue
		}
		area, name, _ := strings.Cut(rest, "/")
		entries++
		// A rule of the app's may name one of its files from the top of its folder. Android gives it from there then.
		if area == "r" {
			for folder, own := range map[string]string{"files/": "f", "databases/": "db", "shared_prefs/": "sp"} {
				if inner, ok := strings.CutPrefix(name, folder); ok {
					area, name = own, inner
					break
				}
			}
		}
		if area == "obb" && obb && h.Typeflag == tar.TypeReg && Local(name) && !strings.Contains(name, "/") {
			if err := w.App(OBBDir, name, h.ModTime, t); err != nil {
				return entries, left, cutShort(err)
			}
			continue
		}
		if !slices.Contains(Areas, area) {
			// The manifest Android writes first, and the caches some makers' Android adds, are no loss.
			if !strings.HasPrefix(area, "_") && area != "c" && area != "a" && area != "obb" && !slices.Contains(left, area) {
				left = append(left, area)
			}
			continue
		}
		if !Local(name) {
			return entries, left, fmt.Errorf("the backup has a file named %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = w.Data(area, name, h.ModTime, false, nil)
		case tar.TypeReg:
			if w.has[dataDir+area+"/"+name] {
				// Two of the app's rules name it, and Android gives it for each.
				continue
			}
			err = w.Data(area, name, h.ModTime, h.FileInfo().Mode()&0o100 != 0, t)
		default:
			// A link, which leads to a place on the old phone.
		}
		if err != nil {
			return entries, left, cutShort(err)
		}
		done(w.Bytes)
	}
	// To the end: the checksum there is right only for a backup that came whole.
	if _, err := io.Copy(io.Discard, plain); err != nil {
		return entries, left, cutShort(err)
	}
	if entries == 0 {
		return 0, nil, nil
	}
	// Android names only what the app has. The areas themselves say that there is nothing else in them.
	for _, area := range Areas {
		if area == "er" || !whole(area) {
			// No part of Android's backup, or one the app kept something of out of it: with nothing here to take its place, a
			// restore leaves what the other phone has there.
			continue
		}
		if err := w.data(dataDir+area+"/", timeZero, false, nil); err != nil {
			return entries, left, err
		}
	}
	return entries, left, nil
}

// cutShort is errCut for a stream that ended too early, and the error itself otherwise.
func cutShort(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, zlib.ErrChecksum) || errors.Is(err, tar.ErrHeader) {
		return errCut
	}
	return err
}
