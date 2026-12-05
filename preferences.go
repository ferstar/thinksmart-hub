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
	Followup int    `json:"followup_seconds"`
	Silence  int    `json:"silence_ms"`
	ASR      string `json:"asr"`
	TTS      string `json:"tts"`
	Cues     bool   `json:"cues"`
	Screen   int    `json:"screen_minutes"`
}

var defaultVoiceSettings = voiceSettings{6, 550, "lan", "xiaoxiao", true, 0}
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
		slices.Contains(screenChoices, s.Screen) &&
		(s.ASR == "lan" || s.ASR == "local") &&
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
		if provider.ID == "deepseek" {
			for _, id := range []string{"deepseek-chat", "deepseek-reasoner"} {
				choice := modelChoice{provider.ID, id}
				if !slices.Contains(choices, choice) {
					choices = append(choices, choice)
				}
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
	var providers []map[string]json.RawMessage
	if err := json.Unmarshal(config.raw["providers"], &providers); err != nil {
		return err
	}
	for index, provider := range config.Providers {
		if provider.ID != choice.Provider || slices.ContainsFunc(provider.Models, func(model map[string]json.RawMessage) bool {
			return modelID(model) == choice.Model
		}) {
			continue
		}
		common := map[string]json.RawMessage{
			"contextWindow":   json.RawMessage("64000"),
			"maxOutputTokens": json.RawMessage("8192"),
			"config":          json.RawMessage(`{"maxTokens":4096}`),
		}
		common["id"], _ = json.Marshal(choice.Model)
		models := append(provider.Models, common)
		providers[index]["models"], _ = json.Marshal(models)
	}
	var selection map[string]json.RawMessage
	if err := json.Unmarshal(config.raw["defaultModel"], &selection); err != nil || selection == nil {
		selection = make(map[string]json.RawMessage)
	}
	selection["providerId"], _ = json.Marshal(choice.Provider)
	selection["modelId"], _ = json.Marshal(choice.Model)
	config.raw["defaultModel"], _ = json.Marshal(selection)
	config.raw["providers"], _ = json.Marshal(providers)
	if err := writeSettings(modelCfg, config.raw); err != nil {
		return fmt.Errorf("save model: %w", err)
	}
	modelRevision.Add(1)
	return nil
}
