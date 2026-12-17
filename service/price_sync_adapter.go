package service

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"gorm.io/gorm"
)

// Never replace a missing measurement with the estimate frozen on submission.
// This check is limited to the two generated protocols, whose final facts
// are required. Other plugins may legitimately bill from the request alone.
func missingTaskAdapterFacts(plugin, name string, estimated, measured map[string]any) bool {
	if !strings.HasPrefix(plugin, "sync_") {
		return false
	}
	for _, protocol := range []string{"openai_video", "openai_image"} {
		if plugin != "sync_"+TaskDigest([]string{name, protocol})[:16] {
			continue
		}
		for _, key := range []string{"seconds", "resolution", "image_count"} {
			if estimated[key] != nil && measured[key] == nil {
				return true
			}
		}
	}
	return false
}

func flagTaskAdapterReview(channel int, plugin, name, reason string) error {
	if channel <= 0 {
		return nil
	}
	query := model.DB.Model(&model.PriceSyncTaskPolicy{}).
		Where("verified_channel = ? AND plugin = ? AND model_name = ? AND enabled = ? AND job_state <> ?", channel, plugin, name, true, reason)
	if reason == "image_submit_404" {
		query = query.Where("job_state <> ?", "upstream_model_unavailable")
	}
	return query.
		Updates(map[string]any{"job_state": reason, "revision": gorm.Expr("revision + 1")}).Error
}

// ReviewImageSubmit404 only affects the published model on this channel.
// A missing endpoint is not proof that the entire upstream group is empty.
func ReviewImageSubmit404(channel int, plugin, name string, body []byte) {
	if !strings.HasPrefix(plugin, "sync_") || plugin != "sync_"+TaskDigest([]string{name, "openai_image"})[:16] {
		return
	}
	reason := "image_submit_404"
	var result struct {
		Error struct{ Code, Message string }
	}
	if len(body) <= 64<<10 && common.Unmarshal(body, &result) == nil {
		switch result.Error.Code {
		case "model_not_found", "model_unavailable", "model_disabled":
			reason = "upstream_model_unavailable"
		default:
			if strings.Contains(result.Error.Message, "不可用或已下架") {
				reason = "upstream_model_unavailable"
			}
		}
	}
	if err := flagTaskAdapterReview(channel, plugin, name, reason); err != nil {
		common.SysError(common.LogText("price sync could not flag the rejected image submission"))
	}
}

//go:embed price_sync_adapter.js
var taskAdapterTemplate []byte
var safeTaskName = regexp.MustCompile(`^[a-zA-Z0-9_./:-]{1,128}$`)
var resolutionName = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,24}$`)

type TaskAdapter struct {
	Key      string `json:"plugin"`
	Version  string `json:"plugin_version"`
	Digest   string `json:"sha256"`
	Protocol string `json:"protocol"`
	Source   []byte `json:"-"`
}

// Only two fixed protocols with bounded quantities are implemented. Never
// generate code from an expression, a request mapping, or an upstream URL.
func TaskAdapterFor(name string, rule TaskRule) *TaskAdapter {
	if !safeTaskName.MatchString(name) || len(rule.Expr) > 16384 {
		return nil
	}
	keys := billingexpr.UsedUsageKeys(rule.Expr)
	schema := map[string]any{}
	protocol := "openai_video"
	if keys["image_count"] && len(keys) == 1 && rule.Fields["image_count"].Unit == "count" {
		protocol = "openai_image"
		schema["image_count"] = map[string]any{"type": "number", "unit": "count", "description": map[string]string{"en": "Image generation unit price", "zh": "图片生成单价"}}
	} else if keys["seconds"] && rule.Fields["seconds"].Unit == "second" && (len(keys) == 1 || len(keys) == 2 && keys["resolution"]) {
		schema["seconds"] = map[string]any{"type": "number", "unit": "second", "description": map[string]string{"en": "Video generation unit price", "zh": "视频生成单价"}}
		if keys["resolution"] {
			values := rule.Fields["resolution"].Enum
			if len(values) == 0 || len(values) > 32 || slices.ContainsFunc(values, func(value string) bool { return !resolutionName.MatchString(value) }) {
				return nil
			}
			schema["resolution"] = map[string]any{"enum": values, "description": map[string]string{"en": "Output video resolution", "zh": "输出视频分辨率"}}
		}
	} else {
		return nil
	}
	key := "sync_" + TaskDigest([]string{name, protocol})[:16]
	profile, _ := common.Marshal(struct {
		Key      string         `json:"key"`
		Model    string         `json:"model"`
		Protocol string         `json:"protocol"`
		Schema   map[string]any `json:"schema"`
	}{key, name, protocol, schema})
	source := bytes.Replace(taskAdapterTemplate, []byte("/*PROFILE*/"), profile, 1)
	return &TaskAdapter{Key: key, Version: "1.0.0", Protocol: protocol, Digest: fmt.Sprintf("%x", sha256.Sum256(source)), Source: source}
}
