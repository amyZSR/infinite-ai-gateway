package operation_setting

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	ModelListDisplayNameOptionKey    = "model_list_setting.display_name_enabled"
	ModelListDeepSeekNativeOptionKey = "model_list_setting.deepseek_native_enabled"
	ModelListBadgesOptionKey         = "model_list_setting.badges"
)

// ModelListSetting decides what the model lists tell client apps besides the
// model IDs. Both switches are off by default.
type ModelListSetting struct {
	// DisplayNameEnabled gives each model of the /v1/models list, in OpenAI's
	// format and in Anthropic's, a name with the group ratio its requests are
	// charged at, such as "gpt-5 · x0.065". Some clients send the name back
	// as the model ID.
	DisplayNameEnabled bool `json:"display_name_enabled"`
	// DeepSeekNativeEnabled answers a request for /models that carries an
	// API key with the model list in DeepSeek's format, which DeepSeek
	// Harness reads; any other request for /models still gets the console.
	DeepSeekNativeEnabled bool `json:"deepseek_native_enabled"`
	// Badges are shown by DeepSeek Harness next to a model's name, by model
	// name.
	Badges map[string]ModelListBadge `json:"badges"`
}

// ModelListBadge is a badge in DeepSeek Harness's format. Text is a string,
// or an object of strings by lowercase language code that includes "en".
// Tone is neutral, info, success or warning; empty means neutral.
type ModelListBadge struct {
	Text any    `json:"text"`
	Tone string `json:"tone,omitempty"`
}

// modelListBadgeMaxChars is the most characters DeepSeek Harness shows in a
// badge. It counts graphemes; counting code points is stricter, so every
// badge accepted here is accepted there.
const modelListBadgeMaxChars = 12

var modelListBadgeTones = []string{"neutral", "info", "success", "warning"}

var modelListSetting = ModelListSetting{Badges: map[string]ModelListBadge{}}

func init() {
	config.GlobalConfig.Register("model_list_setting", &modelListSetting)
}

func GetModelListSetting() *ModelListSetting {
	return &modelListSetting
}

// TextValid reports whether the badge's text is one DeepSeek Harness shows:
// a single line of 1 to 12 characters without control characters, or such
// lines by lowercase language code, one of them "en".
func (b ModelListBadge) TextValid() bool {
	switch text := b.Text.(type) {
	case string:
		return modelListBadgeLineValid(text)
	case map[string]any:
		if _, ok := text["en"]; !ok {
			return false
		}
		for language, value := range text {
			line, ok := value.(string)
			if language == "" || language != strings.ToLower(language) || !ok || !modelListBadgeLineValid(line) {
				return false
			}
		}
		return true
	}
	return false
}

// ToneValid reports whether the badge's tone is one DeepSeek Harness knows.
func (b ModelListBadge) ToneValid() bool {
	return b.Tone == "" || slices.Contains(modelListBadgeTones, b.Tone)
}

func modelListBadgeLineValid(line string) bool {
	if strings.TrimSpace(line) == "" || utf8.RuneCountInString(line) > modelListBadgeMaxChars {
		return false
	}
	return !strings.ContainsFunc(line, unicode.IsControl)
}

// ValidateModelListOption checks a change to the model list settings.
func ValidateModelListOption(key, value string) error {
	switch key {
	case ModelListDisplayNameOptionKey, ModelListDeepSeekNativeOptionKey:
		if _, err := strconv.ParseBool(value); err != nil {
			return common.NewMessage("Invalid model list setting")
		}
	case ModelListBadgesOptionKey:
		var badges map[string]ModelListBadge
		if err := common.UnmarshalJsonStr(value, &badges); err != nil || badges == nil {
			return common.NewMessage("Model badges must be a JSON object that maps model names to badges")
		}
		for modelName, badge := range badges {
			if strings.TrimSpace(modelName) == "" {
				return common.NewMessage("Model badges must be a JSON object that maps model names to badges")
			}
			if !badge.TextValid() {
				return common.NewMessage("The badge text of {{model}} must be 1 to 12 characters on one line, or such texts by lowercase language code including en", map[string]any{"model": modelName})
			}
			if !badge.ToneValid() {
				return common.NewMessage("The badge tone of {{model}} must be neutral, info, success or warning", map[string]any{"model": modelName})
			}
		}
	}
	return nil
}
