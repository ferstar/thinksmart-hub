package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func datedVoicePrompt(now time.Time, text string) string {
	weekdays := [...]string{"日", "一", "二", "三", "四", "五", "六"}
	return fmt.Sprintf("[ThinkSmart 本机时间：%s 星期%s %s]\n%s", now.Format("2006-01-02"), weekdays[now.Weekday()], now.Format("15:04:05 MST (-07:00)"), text)
}

func saveSessionID(path, id string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.WriteString(id + "\n"); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (a *ACP) openVoiceSession(ctx context.Context, model modelChoice, effort string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".local/state/dim/session_id")
	binding := path + ".model"
	profile := model.Provider + "\x00" + model.Model
	if effort != "" && effort != "off" {
		profile += "\x00" + effort
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(profile)))
	record, err := os.ReadFile(binding)
	if errors.Is(err, os.ErrNotExist) {
		if err := saveSessionID(binding, hash); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if strings.TrimSpace(string(record)) != hash {
		path += "." + hash
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read voice session: %w", err)
	}
	params := map[string]any{"cwd": voiceWorkspace, "mcpServers": []any{}}
	if id := strings.TrimSpace(string(data)); id != "" {
		params["sessionId"] = id
		loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, err := a.call(loadCtx, "session/load", params, nil)
		cancel()
		if err == nil {
			a.sessionID = id
			log.Printf("[dim] ACP session resumed: %s", id)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Print("[dim] ACP session load failed; creating a new session")
		delete(params, "sessionId")
	}
	newCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := a.call(newCtx, "session/new", params, nil)
	if err != nil {
		return err
	}
	id, _ := result["sessionId"].(string)
	if id == "" {
		return errors.New("missing ACP sessionId")
	}
	if err := saveSessionID(path, id); err != nil {
		return fmt.Errorf("save voice session: %w", err)
	}
	a.sessionID = id
	log.Printf("[dim] ACP session created: %s", id)
	return nil
}
