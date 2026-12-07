package main

import (
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const slideInterval = 15 * time.Second

type photoFile struct {
	name     string
	size     int64
	modified time.Time
}

type albumSlide struct {
	bitmap       *ui.Bitmap
	index, total int
	paused       bool
}

type photoAlbum struct {
	sync.Mutex
	slide      albumSlide
	actions    chan string
	fullscreen *ui.Bitmap
}

func photoFiles(directory string) []photoFile {
	entries, _ := os.ReadDir(directory)
	var photos []photoFile
	for _, entry := range entries {
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".jpg", ".jpeg", ".png", ".webp":
		default:
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() && info.Size() <= 32<<20 {
			photos = append(photos, photoFile{entry.Name(), info.Size(), info.ModTime()})
		}
	}
	return photos
}

func photoBitmap(path string) *ui.Bitmap {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	config, _, err := image.DecodeConfig(file)
	if err != nil || config.Width < 1 || config.Height < 1 ||
		config.Width > 32_000_000/config.Height {
		return nil
	}
	if _, err := file.Seek(0, 0); err != nil {
		return nil
	}
	source, _, err := image.Decode(file)
	if err != nil {
		return nil
	}
	if edge := max(config.Width, config.Height); edge > 900 {
		resized := image.NewRGBA(image.Rect(0, 0, max(1, config.Width*900/edge), max(1, config.Height*900/edge)))
		draw.ApproxBiLinear.Scale(resized, resized.Bounds(), source, source.Bounds(), draw.Src, nil)
		source = resized
	}
	return ui.NewBitmap(source)
}

func (a *photoAlbum) run(ctx context.Context, panel *voicePanel) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	directory := filepath.Join(home, "Pictures")
	var current photoFile
	var slide albumSlide
	rejected := make(map[string]photoFile)
	cache := make(map[photoFile]*ui.Bitmap)
	var order []photoFile
	var changedAt time.Time
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	action := ""
	for {
		a.Lock()
		viewingPhoto := a.fullscreen != nil
		a.Unlock()
		if viewingPhoto {
			changedAt = time.Now()
		}
		panel.music.Lock()
		musicActive := panel.music.status.active()
		panel.music.Unlock()
		if panel.screenOff.Load() || !panel.homeVisible.Load() || musicActive {
			changedAt = time.Now()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				action = ""
			case action = <-a.actions:
			}
			continue
		}
		photos := photoFiles(directory)
		usable := photos[:0]
		for _, photo := range photos {
			if rejected[photo.name] != photo {
				usable = append(usable, photo)
			}
		}
		photos = usable
		index := 0
		for candidate, photo := range photos {
			if current.name == photo.name {
				index = candidate
				break
			}
		}
		if action == "toggle" {
			slide.paused = !slide.paused
			changedAt = time.Now()
		}
		if len(photos) == 0 {
			current = photoFile{}
			slide.bitmap, slide.index, slide.total = nil, 0, 0
		} else {
			if len(photos) > 1 && (action == "next" || (!slide.paused && time.Since(changedAt) >= slideInterval && slide.bitmap != nil)) {
				index = (index + 1) % len(photos)
				changedAt = time.Now()
			}
			for attempts := 0; attempts < len(photos); attempts++ {
				if slide.bitmap != nil && photos[index] == current {
					break
				}
				current = photos[index]
				slide.bitmap = cache[current]
				if slide.bitmap == nil {
					slide.bitmap = photoBitmap(filepath.Join(directory, current.name))
					if slide.bitmap != nil {
						cache[current] = slide.bitmap
						order = append(order, current)
						if len(order) > 3 {
							delete(cache, order[0])
							order = order[1:]
						}
					}
				}
				changedAt = time.Now()
				if slide.bitmap != nil {
					break
				}
				rejected[current.name] = current
				index = (index + 1) % len(photos)
			}
			slide.index, slide.total = index+1, len(photos)
		}
		a.Lock()
		changed := a.slide != slide
		a.slide = slide
		a.Unlock()
		if changed {
			panel.invalidate()
		}
		select {
		case <-ctx.Done():
			return
		case action = <-a.actions:
		case <-ticker.C:
			action = ""
		}
	}
}

func (a *photoAlbum) send(action string) {
	select {
	case a.actions <- action:
	default:
	}
}

func (a *photoAlbum) showPhoto(bitmap *ui.Bitmap, invalidate func()) {
	a.Lock()
	a.fullscreen = bitmap
	a.Unlock()
	invalidate()
}

func (a *photoAlbum) view(slide albumSlide, width, height float32, invalidate func()) {
	ui.Column().Style(s.Width(width), s.Height(height), s.Radius(32), s.Background(surface)).Children(func() {
		ui.Image(slide.bitmap).
			Fit(ui.Cover).Key("album-photo").Style(s.Width(width), s.Height(height), s.Radius(32)).Label("全屏查看照片").OnClick(func() { a.showPhoto(slide.bitmap, invalidate) })
		ui.Row().Style(s.Position(s.Absolute), s.Right(16), s.Bottom(16), s.Height(44), s.Padding(0, 8, 0, 8), s.Gap(2), s.Radius(22), s.Background(s.RGBA(12, 14, 20, .82)), s.Align(s.Center)).Children(func() {
			if slide.total > 1 {
				title, icon := "暂停轮播", "pause"
				if slide.paused {
					title, icon = "继续轮播", "play"
				}
				iconButton("album-toggle", title, icon, 44, false).OnClick(func() {
					a.send("toggle")
				})
			}
			panelButton("album-index", fmt.Sprintf("%d/%d", slide.index, slide.total), "下一张照片", "", 48, 44, false, true).OnClick(func() {
				if !(slide.total > 1) {
					return
				}
				a.send("next")
			})
		})
	})
}
