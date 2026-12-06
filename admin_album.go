package main

import (
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

var albumImageTypes = map[string]string{"jpeg": "image/jpeg", "png": "image/png", "webp": "image/webp"}

func albumUploadStem(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSuffix(name, path.Ext(name))
	name = strings.Map(func(char rune) rune {
		if unicode.IsControl(char) || unicode.Is(unicode.Cf, char) || char == utf8.RuneError {
			return -1
		}
		return char
	}, name)
	if len(name) > 180 {
		end := 180
		for !utf8.RuneStart(name[end]) {
			end--
		}
		name = name[:end]
	}
	name = strings.Trim(name, " .")
	if name == "" {
		return "照片"
	}
	return name
}

func writeAlbumPhoto(dir, stem, ext string, data []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	pending := ".dim-photo-" + randomID(12)
	file, err := root.OpenFile(pending, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(pending)
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return errors.Join(writeErr, closeErr)
	}
	for attempt := 1; attempt <= 1000; attempt++ {
		name := stem + ext
		if attempt > 1 {
			name = fmt.Sprintf("%s (%d)%s", stem, attempt, ext)
		}
		err := root.Link(pending, name)
		if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return errors.New("同名照片过多，请改名后再上传")
}

func validAlbumName(name string) bool {
	if name == "" || strings.ContainsAny(name, "/\\") {
		return false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

func serveAlbumPhoto(w http.ResponseWriter, r *http.Request, dir string) {
	name := r.URL.Query().Get("name")
	if !validAlbumName(name) {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		http.NotFound(w, r)
		return
	}
	_, format, err := image.DecodeConfig(file)
	contentType := albumImageTypes[format]
	if err != nil || contentType == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func deleteAlbumPhoto(dir, name string) error {
	if !validAlbumName(name) {
		return errors.New("照片不存在")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return errors.New("照片不存在")
	}
	return root.Remove(name)
}
