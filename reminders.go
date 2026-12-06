package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type reminder struct {
	ID   string    `json:"id"`
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

type announcement struct {
	Text     string
	Volume   string
	Reminder bool
}

var announcements = make(chan announcement, 8)
var dismissReminder = make(chan struct{}, 1)

type reminderStore struct {
	sync.Mutex
	path  string
	items []reminder
}

func randomID(size int) string {
	data := make([]byte, size)
	rand.Read(data)
	return hex.EncodeToString(data)
}

func (s *reminderStore) save(items []reminder) error {
	if err := writeSettings(s.path, items); err != nil {
		return err
	}
	s.items = items
	return nil
}

func (s *reminderStore) list() []reminder {
	s.Lock()
	defer s.Unlock()
	return slices.Clone(s.items)
}

func (s *reminderStore) change(action, kind, when, text string) error {
	s.Lock()
	defer s.Unlock()
	items := slices.Clone(s.items)
	switch action {
	case "add":
		var at time.Time
		now := time.Now()
		var err error
		switch kind {
		case "timer":
			var delay time.Duration
			delay, err = time.ParseDuration(when)
			if delay <= 0 || delay > 365*24*time.Hour {
				return errors.New("请输入有效时长，例如 5m 或 30s")
			}
			at = now.Add(delay)
		case "alarm", "reminder":
			at, err = time.Parse(time.RFC3339, when)
			if err != nil {
				at, err = time.ParseInLocation("2006-01-02T15:04", when, time.Local)
			}
			if err != nil && kind == "alarm" {
				var clock time.Time
				clock, err = time.Parse("15:04", when)
				if err == nil {
					at = time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, time.Local)
					if !at.After(now) {
						at = at.AddDate(0, 0, 1)
					}
				}
			}
		default:
			return errors.New("未知提醒类型")
		}
		if err != nil || !at.After(now) {
			return errors.New("请输入未来时间")
		}
		text = strings.TrimSpace(text)
		if text == "" {
			text = map[string]string{"alarm": "闹钟响了", "timer": "计时结束", "reminder": "提醒时间到了"}[kind]
		}
		if len([]rune(text)) > 160 || len(items) >= 64 {
			return errors.New("提醒文字或数量超出限制")
		}
		item := reminder{randomID(5), kind, at, text}
		items = append(items, item)
		slices.SortFunc(items, func(a, b reminder) int { return a.At.Compare(b.At) })
	case "delete":
		index := slices.IndexFunc(items, func(item reminder) bool { return item.ID == when })
		if index < 0 {
			return errors.New("没有找到这条提醒")
		}
		items = slices.Delete(items, index, index+1)
	default:
		return errors.New("未知操作")
	}
	return s.save(items)
}

func (s *reminderStore) run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.Lock()
			if len(s.items) > 0 && !s.items[0].At.After(now) && len(announcements) < cap(announcements) {
				item := s.items[0]
				if err := s.save(slices.Clone(s.items[1:])); err == nil {
					announcements <- announcement{Text: item.Text, Reminder: true}
				}
			}
			s.Unlock()
		}
	}
}

func startUtilities(ctx context.Context) error {
	dir := filepath.Join(setting("XDG_STATE_HOME", filepath.Join(os.Getenv("HOME"), ".local/state")), "dim")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	store := &reminderStore{path: filepath.Join(dir, "reminders.json")}
	if data, err := os.ReadFile(store.path); err == nil {
		if err := json.Unmarshal(data, &store.items); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	socket := filepath.Join(filepath.Dir(screenPath()), "dim-reminders.sock")
	if check, err := net.DialTimeout("unix", socket, 100*time.Millisecond); err == nil {
		check.Close()
		return errors.New("reminder service already running")
	}
	_ = os.Remove(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0600); err != nil {
		listener.Close()
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(store.list()) })
	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "无效请求", 400)
			return
		}
		if err := store.change(r.Form.Get("action"), r.Form.Get("kind"), r.Form.Get("when"), r.Form.Get("text")); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		fmt.Fprintln(w, "已保存")
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 4 * time.Second}
	go server.Serve(listener)
	go func() { <-ctx.Done(); server.Close() }()
	go store.run(ctx)
	startWebAdmin(ctx, store)
	return nil
}

func reminderCLI(args []string) error {
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(filepath.Dir(screenPath()), "dim-reminders.sock"))
		},
	}}
	var response *http.Response
	var err error
	switch {
	case len(args) == 1 && args[0] == "list":
		response, err = client.Get("http://local/")
	case len(args) == 2 && args[0] == "delete":
		response, err = client.PostForm("http://local/", map[string][]string{"action": {"delete"}, "when": {args[1]}})
	case len(args) >= 3 && args[0] == "add":
		response, err = client.PostForm("http://local/", map[string][]string{"action": {"add"}, "kind": {args[1]}, "when": {args[2]}, "text": {strings.Join(args[3:], " ")}})
	default:
		return errors.New("用法：reminder list | delete ID | add timer 5m 文本 | add alarm 07:30 文本 | add reminder 2026-12-06T20:00 文本")
	}
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 65536))
	if err != nil {
		return err
	}
	if response.StatusCode != 200 {
		return errors.New(strings.TrimSpace(string(body)))
	}
	fmt.Print(string(body))
	return nil
}

func requestedVolume(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 100 {
		return "", errors.New("请输入 1 到 100 的音量")
	}
	return strconv.FormatFloat(float64(n)/100, 'f', 2, 64), nil
}
