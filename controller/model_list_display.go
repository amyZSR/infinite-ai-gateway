package controller

import (
	"math"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// ModelListTypeDeepSeek asks ListModels for the model list in DeepSeek's
// format, which DeepSeek's own clients read from the site's /models.
const ModelListTypeDeepSeek = -1

// deepSeekHarnessProduct is the client_metadata key DeepSeek Harness reads.
const deepSeekHarnessProduct = "deepseek-harness"

// deepSeekModel is an entry of DeepSeek's model list, with the fields
// DeepSeek Harness reads. It leaves out the context window and the output
// limit, which the gateway does not know: DeepSeek Harness refuses a model
// whose values are wrong, and assumes text input and output when the
// modalities are left out.
type deepSeekModel struct {
	Id              string         `json:"id"`
	Object          string         `json:"object"`
	OwnedBy         string         `json:"owned_by"`
	Name            string         `json:"name"`
	ApiCapabilities map[string]any `json:"api_capabilities"`
	ClientMetadata  map[string]any `json:"client_metadata,omitempty"`
}

// modelGroupRatios gives each listed model the group ratio its requests are
// charged at: the ratio of the token's group, or for an auto token the ratio
// of the first of its groups that serves the model, the group channel
// selection tries first. A special ratio for the user's group applies, as in
// billing.
func modelGroupRatios(groups modelListGroups, modelNames []string) map[string]float64 {
	ratios := make(map[string]float64, len(modelNames))
	if groups.tokenGroup != "auto" {
		if len(groups.ownerGroups) == 0 {
			return ratios
		}
		ratio := service.GetUserGroupRatio(groups.userGroup, groups.ownerGroups[0])
		for _, name := range modelNames {
			ratios[name] = ratio
		}
		return ratios
	}
	for _, group := range groups.ownerGroups {
		served := model.GetGroupEnabledModels(group)
		ratio := service.GetUserGroupRatio(groups.userGroup, group)
		for _, name := range modelNames {
			if _, found := ratios[name]; !found && slices.Contains(served, name) {
				ratios[name] = ratio
			}
		}
	}
	return ratios
}

// modelNameWithGroupRatio is the name client apps show for a model: its ID
// and the group ratio its requests are charged at, such as "gpt-5 · x0.065".
func modelNameWithGroupRatio(modelName string, ratio float64) string {
	return modelName + " · x" + strconv.FormatFloat(math.Round(ratio*1e6)/1e6, 'f', -1, 64)
}

// nameModelsWithGroupRatio names each model of an OpenAI-format list with
// its ID and group ratio.
func nameModelsWithGroupRatio(groups modelListGroups, models []dto.OpenAIModels) {
	names := make([]string, len(models))
	for i := range models {
		names[i] = models[i].Id
	}
	ratios := modelGroupRatios(groups, names)
	for i := range models {
		if ratio, ok := ratios[models[i].Id]; ok {
			models[i].Name = modelNameWithGroupRatio(models[i].Id, ratio)
		}
	}
}

// deepSeekModelList is the model list in DeepSeek's format. It lists only
// the models the token can call through the Anthropic Messages API, the API
// DeepSeek Harness calls, each named with its group ratio and carrying the
// badge set for it.
func deepSeekModelList(groups modelListGroups, models []dto.OpenAIModels) gin.H {
	// The endpoint types come from the pricing cache, which is refreshed only
	// when read after a minute; without this a model added since then would be
	// left out of the list.
	model.GetPricing()
	callable := make([]dto.OpenAIModels, 0, len(models))
	names := make([]string, 0, len(models))
	for _, m := range models {
		if slices.Contains(model.GetModelSupportEndpointTypes(m.Id), constant.EndpointTypeAnthropic) {
			callable = append(callable, m)
			names = append(names, m.Id)
		}
	}
	ratios := modelGroupRatios(groups, names)
	badges := operation_setting.GetModelListSetting().Badges
	list := make([]deepSeekModel, 0, len(callable))
	for _, m := range callable {
		entry := deepSeekModel{
			Id:              m.Id,
			Object:          "model",
			OwnedBy:         m.OwnedBy,
			Name:            m.Id,
			ApiCapabilities: map[string]any{"anthropic_messages": map[string]any{}},
		}
		if ratio, ok := ratios[m.Id]; ok {
			entry.Name = modelNameWithGroupRatio(m.Id, ratio)
		}
		if badge, ok := badges[m.Id]; ok && badge.TextValid() && badge.ToneValid() {
			entry.ClientMetadata = map[string]any{deepSeekHarnessProduct: map[string]any{"badge": badge}}
		}
		list = append(list, entry)
	}
	return gin.H{"object": "list", "data": list}
}
