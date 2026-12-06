package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"image"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed admin.html
var adminHTML string

func startWebAdmin(ctx context.Context, store *reminderStore) {
	addr := os.Getenv("DIM_ADMIN_ADDR")
	if addr == "" {
		return
	}
	config := filepath.Dir(modelCfg)
	password, err := os.ReadFile(filepath.Join(config, "admin-password"))
	if err != nil || len(strings.TrimSpace(string(password))) < 24 {
		log.Print("[admin] missing or short admin-password")
		return
	}
	key := sha256.Sum256([]byte(strings.TrimSpace(string(password))))
	csrf := randomID(24)
	page := template.Must(template.New("admin").Funcs(template.FuncMap{
		"localTime": func(at time.Time) string { return at.Local().Format("01-02 15:04:05") },
	}).Parse(adminHTML))
	pictures := filepath.Join(os.Getenv("HOME"), "Pictures")
	memory := filepath.Join(voiceWorkspace, "MEMORY.md")
	var writes sync.Mutex
	server := &http.Server{Addr: addr, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16384}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
		user, secret, ok := r.BasicAuth()
		offered := sha256.Sum256([]byte(secret))
		if !ok || user != "dim" || subtle.ConstantTimeCompare(offered[:], key[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="ThinkSmart"`)
			http.Error(w, "需要登录", 401)
			return
		}
		if r.URL.Path == "/album-photo" && (r.Method == "GET" || r.Method == "HEAD") {
			serveAlbumPhoto(w, r, pictures)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case "GET":
			data, err := readSmall(memory, 65536)
			if err != nil && !os.IsNotExist(err) {
				http.Error(w, "读取记忆失败", 500)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			var names []string
			for _, photo := range photoFiles(pictures) {
				names = append(names, photo.name)
			}
			err = page.Execute(w, struct {
				CSRF, Memory, Version, Notice string
				Photos                        []string
				Reminders                     []reminder
			}{csrf, string(data), digest(data), r.URL.Query().Get("notice"), names, store.list()})
			if err != nil {
				log.Printf("[admin] render: %v", err)
			}
		case "POST":
			r.Body = http.MaxBytesReader(w, r.Body, 9<<20)
			var err error
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				err = r.ParseMultipartForm(256 << 10)
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
				}
			} else {
				err = r.ParseForm()
			}
			if err != nil {
				http.Error(w, "请求过大或格式无效", 400)
				return
			}
			if subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(csrf)) != 1 {
				http.Error(w, "表单已失效，请刷新", 403)
				return
			}
			value := r.PostForm.Get
			writes.Lock()
			defer writes.Unlock()
			switch value("action") {
			case "upload":
				err = saveAlbumUpload(r, pictures)
			case "photo-delete":
				err = deleteAlbumPhoto(pictures, value("name"))
			case "memory":
				var current []byte
				current, err = readSmall(memory, 65536)
				if os.IsNotExist(err) {
					err = nil
				}
				if err == nil {
					if digest(current) != value("version") {
						err = errors.New("记忆已被修改，请刷新后再保存")
					} else if text := value("memory"); len(text) <= 65536 && utf8.ValidString(text) {
						err = replaceMemory(memory, text)
					} else {
						err = errors.New("记忆内容过长或格式不正确")
					}
				}
			case "add", "delete":
				err = store.change(value("action"), value("kind"), value("when"), value("text"))
			case "shout":
				var volume string
				volume, err = requestedVolume(value("volume"))
				message := strings.TrimSpace(value("text"))
				if err == nil && (message == "" || len([]rune(message)) > 160) {
					err = errors.New("请输入一到一百六十字")
				}
				if err == nil {
					select {
					case announcements <- announcement{Text: message, Volume: volume}:
					default:
						err = errors.New("播报队列已满")
					}
				}
			default:
				err = errors.New("未知操作")
			}
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			http.Redirect(w, r, "/?notice=%E5%B7%B2%E5%A4%84%E7%90%86", http.StatusSeeOther)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "方法不支持", 405)
		}
	})
	go func() {
		err := server.ListenAndServeTLS(filepath.Join(config, "admin.crt"), filepath.Join(config, "admin.key"))
		if !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[admin] %v", err)
		}
	}()
	go func() { <-ctx.Done(); server.Close() }()
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func readSmall(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("文件过大")
	}
	return data, err
}

func replaceMemory(path, text string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".dim-text-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := io.WriteString(file, text)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func saveAlbumUpload(r *http.Request, dir string) error {
	file, header, err := r.FormFile("photo")
	if err != nil {
		return errors.New("请选择照片")
	}
	defer file.Close()
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("照片不能超过 8 MB")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Height < 1 || config.Width < 1 || config.Width > 16_000_000/config.Height {
		return errors.New("无效照片，或像素数超过 1600 万")
	}
	ext := map[string]string{"jpeg": ".jpg", "png": ".png", "webp": ".webp"}[format]
	if ext == "" {
		return errors.New("仅支持 JPEG、PNG 和 WebP")
	}
	originalExt := filepath.Ext(strings.ReplaceAll(header.Filename, "\\", "/"))
	if strings.EqualFold(originalExt, ext) || (format == "jpeg" && strings.EqualFold(originalExt, ".jpeg")) {
		ext = originalExt
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return writeAlbumPhoto(dir, albumUploadStem(header.Filename), ext, data)
}
