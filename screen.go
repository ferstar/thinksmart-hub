package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

func screenPath() string {
	return filepath.Join(setting("XDG_RUNTIME_DIR", "/run/user/1000"), "thinksmart-screen.json")
}
func screenCommand(args []string) error {
	if len(args) == 1 {
		switch args[0] {
		case "on", "off":
			return updateScreen(args[0], "")
		case "status":
			data, err := os.ReadFile(screenPath())
			if err != nil {
				return err
			}
			fmt.Println(string(data))
			return nil
		}
	}
	if len(args) == 2 && args[0] == "brightness" {
		return updateScreen(args[0], args[1])
	}
	return errors.New("usage: thinksmart-hub screen on|off|status|brightness <0..100|auto>")
}
func updateScreen(action, value string) error {
	path := screenPath()
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	state := map[string]any{}
	data, err := os.ReadFile(path)
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err = dec.Decode(&state); err != nil {
			return err
		}
		if state == nil {
			return errors.New("invalid screen state")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	seq := time.Now().UnixNano()
	switch action {
	case "timeout":
		seconds, err := strconv.Atoi(value)
		if err != nil || seconds < 0 {
			return errors.New("invalid screen timeout")
		}
		state["idle"], state["after"] = seconds, seconds
		state["seq"] = seq
		delete(state, "poke")
	case "off":
		state["hold"] = false
		state["blank_seq"] = seq
		delete(state, "poke")
	case "night":
		if value == "true" {
			state["night"] = true
		} else {
			delete(state, "night")
		}
	case "release":
		if state["hold"] != true {
			return nil
		}
		state["hold"] = false
		state["seq"] = seq
		after := state["idle"]
		if after == nil {
			after = 300
		}
		state["after"] = after
		delete(state, "poke")
	case "on", "hold", "brightness":
		if action == "hold" {
			state["hold"] = true
		}
		if action == "brightness" {
			if value == "auto" {
				delete(state, "brightness")
			} else {
				n, err := strconv.Atoi(value)
				if err != nil || n < 0 || n > 100 {
					return errors.New("brightness must be 0..100 or auto")
				}
				state["brightness"] = n
			}
			state["dim"] = false
		}
		state["seq"] = seq
		if action == "brightness" {
			delete(state, "poke")
		} else {
			state["poke"] = true
		}
	default:
		return errors.New("invalid screen action")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".dim-screen-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(state)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if action == "release" || action == "timeout" || action == "night" {
		return nil
	}
	if socket, err := os.Stat(filepath.Join(filepath.Dir(path), "dim-display")); err == nil && socket.Mode()&os.ModeSocket != 0 {
		return nil
	}
	mode := "0"
	if action == "off" {
		mode = "3"
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "busctl", "--user", "set-property", "org.gnome.Mutter.DisplayConfig", "/org/gnome/Mutter/DisplayConfig", "org.gnome.Mutter.DisplayConfig", "PowerSaveMode", "i", mode).Run()
}
