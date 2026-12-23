package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
)

type voiceSettings struct {
	Followup           int    `json:"followup_seconds"`
	Silence            int    `json:"silence_ms"`
	ASR                string `json:"asr"`
	TTS                string `json:"tts"`
	Cues               bool   `json:"cues"`
	Screen             int    `json:"screen_minutes"`
	ProximityWake      bool   `json:"proximity_wake"`
	ProximityThreshold uint16 `json:"proximity_threshold"`
	AutoRotate         bool   `json:"auto_rotate"`
	KnockEnabled       bool   `json:"knock_enabled"`
	KnockAction        string `json:"knock_action"`
	NightClock         bool   `json:"night_clock"`
	NightThreshold     uint16 `json:"night_threshold_raw"`
}

var defaultVoiceSettings = voiceSettings{
	Followup: 6, Silence: 550, ASR: "lan", TTS: "xiaoxiao", Cues: true,
	ProximityWake: true, ProximityThreshold: 50, KnockAction: "toggle", NightThreshold: 20,
}
var liveVoiceSettings atomic.Pointer[voiceSettings]
var modelRevision atomic.Uint64

func prepareModelDaemon(ctx context.Context) (func() error, error) {
	data, err := os.ReadFile(modelCfg)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".local/state/dim/active-model-profile")
	hash := fmt.Sprintf("%x\n", sha256.Sum256(data))
	previous, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(previous) > 0 && string(previous) != hash {
		reload, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if err := exec.CommandContext(reload, "dimcode", "daemon", "stop", "--home", dimHome).Run(); err != nil {
			return nil, fmt.Errorf("reload ACP daemon: %w", err)
		}
	}
	return func() error { return saveSessionID(path, hash[:len(hash)-1]) }, nil
}

var followupChoices = []int{0, 4, 6, 8, 12}
var silenceChoices = []int{400, 550, 800, 1200}
var screenChoices = []int{1, 3, 5, 10, 30, 0}

func currentVoiceSettings() voiceSettings {
	if settings := liveVoiceSettings.Load(); settings != nil {
		return *settings
	}
	return defaultVoiceSettings
}

func voiceSettingsPath() string {
	return filepath.Join(filepath.Dir(modelCfg), "voice-settings.json")
}

func readVoiceSettings() voiceSettings {
	settings := defaultVoiceSettings
	data, err := os.ReadFile(voiceSettingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return settings
	}
	if err == nil {
		err = json.Unmarshal(data, &settings)
	}
	if err != nil || !settings.valid() {
		log.Print("[settings] invalid voice settings, using defaults")
		return defaultVoiceSettings
	}
	return settings
}

func (s voiceSettings) valid() bool {
	return slices.Contains(followupChoices, s.Followup) &&
		slices.Contains(silenceChoices, s.Silence) &&
		slices.Contains(screenChoices, s.Screen) && s.ProximityThreshold > 0 && s.NightThreshold > 0 &&
		(s.KnockAction == "toggle" || s.KnockAction == "next" || s.KnockAction == "screen") &&
		(s.ASR == "lan" || s.ASR == "local" || s.ASR == "duplex") &&
		(s.TTS == "xiaoxiao" || s.TTS == "yunxi" || s.TTS == "local")
}

func writeSettings(path string, data any) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".dim-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func saveVoiceSettings(settings voiceSettings) error {
	if !settings.valid() {
		return errors.New("invalid voice settings")
	}
	if err := writeSettings(voiceSettingsPath(), settings); err != nil {
		return err
	}
	previous := currentVoiceSettings()
	liveVoiceSettings.Store(&settings)
	if previous.Screen != settings.Screen {
		return syncScreenTimeout(settings)
	}
	return nil
}

func syncScreenTimeout(settings voiceSettings) error {
	return updateScreen("timeout", strconv.Itoa(settings.Screen*60))
}

type modelChoice struct {
	Provider string `json:"providerId"`
	Model    string `json:"modelId"`
}

type modelConfiguration struct {
	Default   modelChoice     `json:"defaultModel"`
	Providers []modelProvider `json:"providers"`
	raw       map[string]json.RawMessage
}

type modelProvider struct {
	ID     string                       `json:"id"`
	Models []map[string]json.RawMessage `json:"models"`
}

func readModelConfiguration() (modelConfiguration, error) {
	var config modelConfiguration
	data, err := os.ReadFile(modelCfg)
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return config, err
	}
	if err := json.Unmarshal(data, &config.raw); err != nil {
		return config, err
	}
	return config, nil
}

func modelID(model map[string]json.RawMessage) string {
	var id string
	_ = json.Unmarshal(model["id"], &id)
	return id
}

func (c modelConfiguration) choices() []modelChoice {
	var choices []modelChoice
	for _, provider := range c.Providers {
		for _, model := range provider.Models {
			if id := modelID(model); id != "" {
				choices = append(choices, modelChoice{provider.ID, id})
			}
		}
	}
	return choices
}

func saveModelChoice(choice modelChoice) error {
	config, err := readModelConfiguration()
	if err != nil {
		return err
	}
	if !slices.Contains(config.choices(), choice) {
		return errors.New("model not available")
	}
	if config.Default == choice {
		return nil
	}
	var selection map[string]json.RawMessage
	if err := json.Unmarshal(config.raw["defaultModel"], &selection); err != nil || selection == nil {
		selection = make(map[string]json.RawMessage)
	}
	selection["providerId"], _ = json.Marshal(choice.Provider)
	selection["modelId"], _ = json.Marshal(choice.Model)
	config.raw["defaultModel"], _ = json.Marshal(selection)
	if err := writeSettings(modelCfg, config.raw); err != nil {
		return fmt.Errorf("save model: %w", err)
	}
	modelRevision.Add(1)
	return nil
}

func jsonObject(raw json.RawMessage) map[string]json.RawMessage {
	var object map[string]json.RawMessage
	_ = json.Unmarshal(raw, &object)
	if object == nil {
		object = make(map[string]json.RawMessage)
	}
	return object
}

func (c modelConfiguration) thinking() (string, bool) {
	if c.Default.Provider != "deepseek" {
		return "", false
	}
	for _, provider := range c.Providers {
		if provider.ID != c.Default.Provider {
			continue
		}
		for _, model := range provider.Models {
			if modelID(model) != c.Default.Model {
				continue
			}
			options := jsonObject(jsonObject(jsonObject(model["config"])["providerOptions"])["openai-compatible"])
			var mode, effort string
			_ = json.Unmarshal(jsonObject(options["thinking"])["type"], &mode)
			_ = json.Unmarshal(options["reasoningEffort"], &effort)
			if mode == "disabled" {
				return "off", true
			}
			if slices.Contains([]string{"low", "high", "max"}, effort) {
				return effort, true
			}
			return "default", true
		}
	}
	return "", false
}

func saveThinking(choice modelChoice, effort string) error {
	config, err := readModelConfiguration()
	if err != nil {
		return err
	}
	if _, supported := config.thinking(); !supported || config.Default != choice ||
		!slices.Contains([]string{"default", "off", "low", "high", "max"}, effort) {
		return errors.New("thinking setting not available")
	}
	var providers []map[string]json.RawMessage
	if err := json.Unmarshal(config.raw["providers"], &providers); err != nil {
		return err
	}
	for index, provider := range config.Providers {
		if provider.ID != choice.Provider {
			continue
		}
		for _, model := range provider.Models {
			if modelID(model) != choice.Model {
				continue
			}
			settings := jsonObject(model["config"])
			options := jsonObject(settings["providerOptions"])
			compatible := jsonObject(options["openai-compatible"])
			delete(compatible, "thinking")
			delete(compatible, "reasoningEffort")
			switch effort {
			case "off":
				compatible["thinking"] = json.RawMessage(`{"type":"disabled"}`)
			case "default":
			default:
				compatible["thinking"] = json.RawMessage(`{"type":"enabled"}`)
				compatible["reasoningEffort"], _ = json.Marshal(effort)
			}
			options["openai-compatible"], _ = json.Marshal(compatible)
			settings["providerOptions"], _ = json.Marshal(options)
			model["config"], _ = json.Marshal(settings)
		}
		providers[index]["models"], _ = json.Marshal(provider.Models)
	}
	config.raw["providers"], _ = json.Marshal(providers)
	if err := writeSettings(modelCfg, config.raw); err != nil {
		return err
	}
	modelRevision.Add(1)
	return nil
}
