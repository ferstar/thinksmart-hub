package main

import (
	"fmt"
)

func settingOptions[T comparable](p *voicePanel, key, title string, active T, options []T, caption func(T) string, change func(T)) {
	settingsRow(title, "", func() {
		for index, value := range options {
			text := caption(value)
			if active == value {
				text = "● " + text
			}
			width := max(100, float32(len([]rune(text)))*21+22)
			if p.layoutWidth < 1000 {
				width = max(74, float32(len([]rune(text)))*18+16)
			}
			touchAction(fmt.Sprintf("%s-%d", key, index), text, width, "", func() {
				if !(active != value) {
					return
				}
				change(value)
				p.invalidate()
			})
		}
	})
}

func (s *settingsPanel) voiceView(p *voicePanel) {
	settings := currentVoiceSettings()
	save := func() {
		s.preferenceNotice = "已保存"
		if err := saveVoiceSettings(settings); err != nil {
			s.preferenceNotice = "应用设置失败，请重试"
		}
	}
	settingOptions(p, "followup", "续聊窗口", settings.Followup, followupChoices, func(seconds int) string {
		if seconds == 0 {
			return "关闭"
		}
		return fmt.Sprintf("%d 秒", seconds)
	}, func(value int) { settings.Followup = value; save() })
	settingOptions(p, "silence", "静音断句", settings.Silence, silenceChoices, func(ms int) string {
		return fmt.Sprintf("%d ms", ms)
	}, func(value int) { settings.Silence = value; save() })
	settingOptions(p, "asr", "语音识别", settings.ASR, []string{"lan", "local", "duplex"}, func(value string) string {
		return map[string]string{"lan": "局域网优先", "local": "仅本地", "duplex": "本地全双工"}[value]
	}, func(value string) {
		if value == "duplex" && !duplexAvailable.Load() {
			s.preferenceNotice = "请先配置全双工识别模型和 AEC"
			return
		}
		settings.ASR = value
		save()
	})
	settingOptions(p, "tts", "回复声音", settings.TTS, []string{"xiaoxiao", "yunxi", "local"}, func(value string) string {
		return map[string]string{"xiaoxiao": "Edge 晓晓", "yunxi": "Edge 云希", "local": "仅本地"}[value]
	}, func(value string) { settings.TTS = value; save() })
	settingOptions(p, "cues", "状态提示音", settings.Cues, []bool{true, false}, func(value bool) string {
		if value {
			return "开启"
		}
		return "关闭"
	}, func(value bool) { settings.Cues = value; save() })
	settingOptions(p, "screen-timeout", "自动熄屏", settings.Screen, screenChoices, func(minutes int) string {
		if minutes == 0 {
			return "从不"
		}
		return fmt.Sprintf("%d 分钟", minutes)
	}, func(value int) { settings.Screen = value; save() })
	settingOptions(p, "proximity-wake", "接近传感器唤醒", settings.ProximityWake, []bool{true, false}, func(value bool) string {
		if value {
			return "开启"
		}
		return "关闭"
	}, func(value bool) { settings.ProximityWake = value; save() })
	if s.preferenceNotice != "" {
		label(s.preferenceNotice, 18, mint)
	}
}

func (s *settingsPanel) hardwareView(p *voicePanel, state panelState) {
	settings := currentVoiceSettings()
	save := func() {
		s.preferenceNotice = "已保存"
		if err := saveVoiceSettings(settings); err != nil {
			s.preferenceNotice = "应用设置失败，请重试"
		}
	}
	toggle := func(enabled bool) string {
		if enabled {
			return "开启"
		}
		return "关闭"
	}
	settingsRow("设备温度", state.thermal, func() {})
	settingOptions(p, "auto-rotate", "自动旋转", settings.AutoRotate, []bool{true, false}, toggle, func(value bool) {
		settings.AutoRotate = value
		save()
	})
	settingOptions(p, "knock", "双击机身", settings.KnockEnabled, []bool{true, false}, toggle, func(value bool) {
		settings.KnockEnabled = value
		save()
	})
	settingOptions(p, "knock-action", "双击操作", settings.KnockAction, []string{"toggle", "next", "screen"}, func(value string) string {
		return map[string]string{"toggle": "播放 / 暂停", "next": "下一首", "screen": "亮屏"}[value]
	}, func(value string) {
		settings.KnockAction = value
		save()
	})
	settingOptions(p, "night-clock", "暗夜时钟模式", settings.NightClock, []bool{true, false}, toggle, func(value bool) {
		settings.NightClock = value
		save()
	})
	settingOptions(p, "night-threshold", "暗光阈值", settings.NightThreshold, []uint16{5, 20, 50, 250}, func(value uint16) string {
		return fmt.Sprintf("%d", value)
	}, func(value uint16) {
		settings.NightThreshold = value
		save()
	})
	if s.preferenceNotice != "" {
		label(s.preferenceNotice, 18, mint)
	}
}

func (s *settingsPanel) modelView(p *voicePanel) {
	config, err := readModelConfiguration()
	if err != nil {
		label("无法读取模型配置", 22, mutedInk)
		return
	}
	settingsRow("当前模型", config.Default.Provider+" / "+config.Default.Model, func() {})
	if effort, supported := config.thinking(); supported {
		settingOptions(p, "thinking", "思考深度", effort, []string{"default", "off", "low", "high", "max"}, func(value string) string {
			return map[string]string{"default": "默认", "off": "关闭", "low": "低", "high": "高", "max": "最高"}[value]
		}, func(value string) {
			s.preferenceNotice = "思考深度已保存"
			if err := saveThinking(config.Default, value); err != nil {
				s.preferenceNotice = "思考深度保存失败"
			}
		})
	}
	label("下次提问生效，各模型和思考档位分别保留对话", 18, mutedInk)
	choices := config.choices()
	first, end := s.pages(p, len(choices))
	for _, choice := range choices[first:end] {
		settingsRow(choice.Model, choice.Provider, func() {
			if choice == config.Default {
				label("已选用", 19, mint)
			} else {
				touchAction("model-"+choice.Provider+"/"+choice.Model, "选用", 110, "connect", func() {
					s.preferenceNotice = "模型已保存"
					if err := saveModelChoice(choice); err != nil {
						s.preferenceNotice = "模型保存失败"
					}
					p.invalidate()
				})
			}
		})
	}
	if s.preferenceNotice != "" {
		label(s.preferenceNotice, 18, mint)
	}
}
