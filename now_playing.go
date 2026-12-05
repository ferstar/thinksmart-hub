package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

type musicLine struct {
	At   int64  `json:"at_ms"`
	Text string `json:"text"`
}

type musicStatus struct {
	State, Title, Artist, Album, Cover, Error string
	TrackID                                   string `json:"track_id"`
	Position                                  int64  `json:"position_ms"`
	Duration                                  int64  `json:"duration_ms"`
	LyricsLoaded                              bool   `json:"lyrics_loaded"`
	Lyrics                                    []musicLine
}

func (s musicStatus) active() bool {
	return s.Title != "" && (s.State == "playing" || s.State == "paused" || s.State == "loading")
}

type musicPanel struct {
	sync.Mutex
	status   musicStatus
	art      *ui.Bitmap
	notice   string
	commands chan string
}

func musicCommand(ctx context.Context, command string) (musicStatus, error) {
	var status musicStatus
	socket := filepath.Join(filepath.Dir(screenPath()), "mygo-music-voice.sock")
	conn, err := (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext(ctx, "unix", socket)
	if err != nil {
		return status, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
	if err := json.NewEncoder(conn).Encode(map[string]string{"command": command}); err != nil {
		return status, err
	}
	err = json.NewDecoder(io.LimitReader(conn, 2<<20)).Decode(&status)
	return status, err
}

func coverBitmap(ctx context.Context, location string) *ui.Bitmap {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	parsed, err := url.Parse(location)
	if err != nil {
		return nil
	}
	if parsed.Scheme == "file" && parsed.Host == "" {
		return photoBitmap(parsed.Path)
	}
	if parsed.Scheme == "" && filepath.IsAbs(location) {
		return photoBitmap(location)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil
	}
	const coverLimit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, coverLimit+1))
	if err != nil || len(data) > coverLimit {
		return nil
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 16_000_000/config.Height {
		return nil
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if edge := max(config.Width, config.Height); edge > 420 {
		thumbnail := image.NewRGBA(image.Rect(0, 0, max(1, config.Width*420/edge), max(1, config.Height*420/edge)))
		draw.ApproxBiLinear.Scale(thumbnail, thumbnail.Bounds(), source, source.Bounds(), draw.Src, nil)
		source = thumbnail
	}
	return ui.NewBitmap(source)
}

func (m *musicPanel) run(ctx context.Context, invalidate func()) {
	type coverResult struct {
		location string
		bitmap   *ui.Bitmap
	}
	covers := make(chan coverResult, 4)
	cache := make(map[string]*ui.Bitmap)
	var order []string
	var cancelCover context.CancelFunc
	defer func() {
		if cancelCover != nil {
			cancelCover()
		}
	}()
	var current musicStatus
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()
	failures := 0
	for {
		next, err := musicCommand(ctx, "status")
		if err == nil {
			failures = 0
		} else {
			failures++
			if failures < 2 {
				next = current
			}
		}
		var art *ui.Bitmap
		newCover := next.Cover != current.Cover
		if newCover {
			if cancelCover != nil {
				cancelCover()
			}
			if next.Cover != "" {
				if cached, ok := cache[next.Cover]; ok {
					art = cached
				} else {
					loadCtx, cancel := context.WithCancel(ctx)
					cancelCover = cancel
					go func(location string) {
						bitmap := coverBitmap(loadCtx, location)
						select {
						case covers <- coverResult{location, bitmap}:
						case <-loadCtx.Done():
						}
					}(next.Cover)
				}
			}
		}
		if next.active() || current.active() {
			m.Lock()
			m.status = next
			if newCover {
				m.art = art
			}
			if !next.active() {
				m.notice = ""
			}
			m.Unlock()
			invalidate()
		}
		current = next
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				waiting = false
			case cover := <-covers:
				if cover.bitmap != nil {
					if _, exists := cache[cover.location]; !exists {
						order = append(order, cover.location)
					}
					cache[cover.location] = cover.bitmap
					if len(order) > 12 {
						delete(cache, order[0])
						order = order[1:]
					}
				}
				if cover.location == current.Cover {
					m.Lock()
					m.art = cover.bitmap
					m.Unlock()
					invalidate()
				}
			case command := <-m.commands:
				reply, err := musicCommand(ctx, command)
				m.Lock()
				m.notice = ""
				if err != nil || reply.Error != "" {
					m.notice = "暂时无法控制音乐"
				}
				m.Unlock()
				invalidate()
				waiting = false
			}
		}
	}
}

func musicTime(ms int64) string {
	seconds := max(int64(0), ms/1000)
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

func renderMusicLyrics(c *ui.Context, status musicStatus) {
	if len(status.Lyrics) == 0 {
		message := "正在加载歌词"
		if status.LyricsLoaded {
			message = "暂无同步歌词"
		}
		label(c, message, 18, mutedInk)
		return
	}
	index, exact := slices.BinarySearchFunc(status.Lyrics, status.Position, func(line musicLine, ms int64) int {
		switch {
		case line.At < ms:
			return -1
		case line.At > ms:
			return 1
		default:
			return 0
		}
	})
	if !exact {
		index--
	}
	for row := index - 1; row <= index+1; row++ {
		text, size, color := " ", float32(19), mutedInk
		if row >= 0 && row < len(status.Lyrics) {
			text = status.Lyrics[row].Text
		}
		if row == index {
			size, color = 25, mint
		}
		label(c, text, size, color).FillWidth().MaxLines(1)
	}
}

func (m *musicPanel) view(c *ui.Context, status musicStatus, art *ui.Bitmap, notice string, width, height float32) {
	ui.Column(c).Width(width).Height(height).Padding(20).Gap(12).Radius(24).Background(surface).Children(func() {
		title := map[string]string{"playing": "正在播放", "paused": "音乐已暂停", "loading": "正在加载音乐"}[status.State]
		label(c, title, 18, mint)
		artSize := max(float32(56), min(125, height*.24))
		ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
			if art != nil {
				ui.Image(c.Key("music-cover"), art).Size(artSize, artSize).Fit(ui.Cover).Radius(14)
			} else {
				ui.Box(c).Size(artSize, artSize).Radius(14).Background(ui.Hex("#25423a")).Center().Children(func() {
					ui.Icon(c, controlIcons["music"]).FontSize(45).TextColor(mint)
				})
			}
			ui.Column(c).Grow(1).Gap(5).Children(func() {
				label(c, status.Title, 29, ink).Bold().FillWidth().MaxLines(2)
				label(c, status.Artist, 20, mutedInk).FillWidth().MaxLines(1)
				if status.Album != "" {
					label(c, status.Album, 17, mutedInk).FillWidth().MaxLines(1)
				}
			})
		})
		ui.Column(c).FillWidth().Grow(1).Gap(5).Justify(ui.Center).Children(func() { renderMusicLyrics(c, status) })
		line := max(float32(1), width-40)
		ratio := float32(0)
		if status.Duration > 0 {
			ratio = min(1, max(0, float32(status.Position)/float32(status.Duration)))
		}
		ui.Row(c).Width(line).Height(5).Radius(3).Background(ui.Hex("#38524a")).Children(func() {
			ui.Box(c).Width(line * ratio).Height(5).Radius(3).Background(mint)
		})
		ui.Row(c).FillWidth().Children(func() {
			label(c, musicTime(status.Position), 16, mutedInk)
			ui.Spacer(c)
			if strings.TrimSpace(notice) != "" {
				label(c, notice, 16, mint)
				ui.Spacer(c)
			}
			duration := "—"
			if status.Duration > 0 {
				duration = musicTime(status.Duration)
			}
			label(c, duration, 16, mutedInk)
		})
		action, caption, icon := "pause", "暂停", "pause"
		if status.State == "paused" {
			action, caption, icon = "resume", "播放", "play"
		}
		ui.Row(c).FillWidth().Gap(8).Justify(ui.Center).Children(func() {
			for _, item := range []struct{ action, title, icon string }{
				{"previous", "上一首", "previous"}, {action, caption, icon}, {"next", "下一首", "next"}, {"stop", "停止", "stop"},
			} {
				if touch(c, "music-"+item.action, item.title, max(64, (width-64)/4), item.icon) {
					select {
					case m.commands <- item.action:
					default:
					}
				}
			}
		})
	})
}
