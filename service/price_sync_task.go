package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

type TaskRule struct {
	Branch string                               `json:"branch"`
	Mode   string                               `json:"mode"`
	Expr   string                               `json:"expr"`
	Fields map[string]jsplugin.UsageFieldSchema `json:"fields"`
}

type TaskPriceInput struct {
	UpstreamID  string     `json:"upstream_id"`
	Group       string     `json:"group"`
	ChannelID   int        `json:"channel_id"`
	Model       string     `json:"model"`
	Rules       []TaskRule `json:"rules"`
	Endpoints   []string   `json:"endpoints"`
	Ordinary    bool       `json:"ordinary"`
	InspectOnly bool       `json:"inspect_only,omitempty"`
}

type TaskPriceResult struct {
	RuleHashes    map[string]string         `json:"rule_hashes,omitempty"`
	Input         TaskPriceInput            `json:"-"`
	Adapter       *TaskAdapter              `json:"adapter,omitempty"`
	State         string                    `json:"state"`
	Managed       bool                      `json:"managed"`
	Automatic     bool                      `json:"automatic,omitempty"`
	PriceCurrent  bool                      `json:"price_current,omitempty"`
	BillingKinds  []string                  `json:"billing_kinds,omitempty"`
	BranchIssues  map[string][]string       `json:"branch_issues,omitempty"`
	Unsafe        bool                      `json:"unsafe,omitempty"`
	Plugin        string                    `json:"plugin,omitempty"`
	PluginVersion string                    `json:"plugin_version,omitempty"`
	SHA256        string                    `json:"sha256,omitempty"`
	Branch        string                    `json:"branch,omitempty"`
	Protocols     []string                  `json:"protocols,omitempty"`
	Contracts     map[string]string         `json:"contracts,omitempty"`
	Issues        []string                  `json:"issues,omitempty"`
	Plan          string                    `json:"plan,omitempty"`
	Version       string                    `json:"version,omitempty"`
	PriceHash     string                    `json:"price_hash,omitempty"`
	Policy        model.PriceSyncTaskPolicy `json:"-"`
	Channel       *model.Channel            `json:"-"`
	Change        model.ModelPricingChange  `json:"-"`
	Rule          TaskRule                  `json:"-"`
}

func TaskDigest(value any) string {
	data, _ := common.Marshal(value)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// AutomaticTaskContract makes automatic policies fail closed on a gateway
// which predates explicit, revocable grants.
func AutomaticTaskContract(contract string) string {
	return TaskDigest([]string{"grant-v1", contract})
}

func TaskScope(id, group, name string) string { return TaskDigest([]string{id, group, name}) }

func TaskSource(id string) (operation_setting.UpstreamPriceSyncUpstream, bool) {
	for _, up := range operation_setting.UpstreamPriceSyncUpstreams() {
		if up.ID == id && up.Enabled {
			return up, true
		}
	}
	return operation_setting.UpstreamPriceSyncUpstream{}, false
}

// A flat task tier needs no usage facts. Only accept a literal positive amount,
// and retain that amount in the approval contract.
func literalTaskTier(node ast.Node) bool {
	call, ok := node.(*ast.CallNode)
	if !ok || len(call.Arguments) != 2 {
		return false
	}
	id, ok := call.Callee.(*ast.IdentifierNode)
	label, literal := call.Arguments[0].(*ast.StringNode)
	if !ok || id.Value != "tier" || !literal || strings.TrimSpace(label.Value) == "" {
		return false
	}
	switch n := call.Arguments[1].(type) {
	case *ast.IntegerNode:
		return n.Value > 0
	case *ast.FloatNode:
		return n.Value > 0 && !math.IsInf(n.Value, 0)
	}
	return false
}

// The contract freezes units, branches and the expression tree. A coefficient
// multiplying a measured fact may change without granting new access to facts.
func taskContract(rule TaskRule, input TaskPriceInput) string {
	if len(rule.Expr) > 16384 || rule.Mode != "tiered_expr" || len(rule.Fields) > 64 || strings.Contains(rule.Expr, "|||") {
		return ""
	}
	v, body := billingexpr.ParseExprVersion(rule.Expr)
	tree, err := parser.Parse(body)
	if err != nil {
		return ""
	}
	dynamic := false
	ast.Find(tree.Node, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallNode); ok {
			if id, ok := call.Callee.(*ast.IdentifierNode); ok && id.Value == "u" {
				if len(call.Arguments) != 1 {
					dynamic = true
				} else if _, ok := call.Arguments[0].(*ast.StringNode); !ok {
					dynamic = true
				}
			}
		}
		return false
	})
	_, scaled := taskUnitPrices(tree.Node, rule.Fields)
	if dynamic {
		return ""
	}
	if _, err := billingexpr.CompileFromCache(rule.Expr); err != nil || billingexpr.UsesChatQuantities(rule.Expr) ||
		(len(billingexpr.UsedUsageKeys(rule.Expr)) == 0 && !literalTaskTier(tree.Node)) {
		return ""
	}
	// Sort the field names explicitly. Map iteration and display labels must
	// never invalidate an approval.
	fields := []any{}
	for _, name := range slices.Sorted(maps.Keys(billingexpr.UsedUsageKeys(rule.Expr))) {
		f := rule.Fields[name]
		fields = append(fields, []any{name, f.Type, f.Unit, slices.Sorted(slices.Values(f.Enum))})
	}
	identity := []any{input.UpstreamID, input.Group, input.Model, rule.Branch, v, tree.Node.String(), fields, input.Endpoints, input.Ordinary}
	if scaled {
		// Legacy approvals froze the token price (including a literal 1).
		// They must not silently acquire permission to change this coefficient.
		identity = append(identity, "token-per-million-v1")
	}
	return TaskDigest(identity)
}

// Only visit price leaves. A multiplication in a condition or in an
// arbitrary expression is never an adjustable price. Mutate the parsed
// copy, never the source expression used for billing.
func taskUnitPrices(root ast.Node, fields map[string]jsplugin.UsageFieldSchema) ([]float64, bool) {
	var prices []float64
	var scaled bool
	var visit func(ast.Node)
	visit = func(node ast.Node) {
		if cond, ok := node.(*ast.ConditionalNode); ok {
			visit(cond.Exp1)
			visit(cond.Exp2)
			return
		}
		if call, ok := node.(*ast.CallNode); ok {
			id, ok := call.Callee.(*ast.IdentifierNode)
			if !ok || id.Value != "tier" || len(call.Arguments) != 2 {
				return
			}
			node = call.Arguments[1]
		}
		mul, ok := node.(*ast.BinaryNode)
		if !ok {
			return
		}
		perMillion := mul.Operator == "/"
		if perMillion {
			divisor, literal := mul.Right.(*ast.IntegerNode)
			if !literal || divisor.Value != 1_000_000 {
				return
			}
			mul, ok = mul.Left.(*ast.BinaryNode)
		}
		if !ok || mul.Operator != "*" {
			return
		}
		call, ok := mul.Left.(*ast.CallNode)
		if !ok || len(call.Arguments) != 1 {
			return
		}
		id, ok := call.Callee.(*ast.IdentifierNode)
		key, literal := call.Arguments[0].(*ast.StringNode)
		if !ok || id.Value != "u" || !literal {
			return
		}
		if fields != nil && perMillion && fields[key.Value].Unit != "token" {
			return
		}
		var price float64
		switch n := mul.Right.(type) {
		case *ast.IntegerNode:
			price = float64(n.Value)
		case *ast.FloatNode:
			price = n.Value
		default:
			return
		}
		if !(price > 0) || math.IsInf(price, 0) {
			return
		}
		prices = append(prices, price)
		scaled = scaled || perMillion
		mul.Right = &ast.IntegerNode{Value: 1}
	}
	visit(root)
	return prices, scaled
}

func TaskFieldIssues(rule TaskRule, local map[string]jsplugin.UsageFieldSchema) []string {
	var issues []string
	for _, key := range slices.Sorted(maps.Keys(billingexpr.UsedUsageKeys(rule.Expr))) {
		expected, declared := rule.Fields[key]
		actual, available := local[key]
		switch {
		case !available:
			issues = append(issues, key+" (missing)")
		case !declared:
			issues = append(issues, key+" (upstream)")
		case expected.Type != actual.Type || expected.Unit != actual.Unit ||
			!slices.Equal(slices.Sorted(slices.Values(expected.Enum)), slices.Sorted(slices.Values(actual.Enum))):
			issues = append(issues, key+" ("+actual.Unit+" / "+expected.Unit+")")
		}
	}
	return issues
}

func TaskPluginDigest(plugin *jsplugin.LoadedPlugin) (string, error) {
	if jsplugin.DefaultRegistry.ActiveOverridePlugins()[plugin.Meta.Key] != nil {
		row, err := model.GetTaskPluginVersion(plugin.Meta.Key, "")
		if err != nil || row == nil || !row.Active || !row.Enabled || row.Version != plugin.Meta.Version {
			return "", errors.New("plugin runtime changed")
		}
		if fmt.Sprintf("%x", sha256.Sum256([]byte(row.Source))) != row.SourceHash {
			return "", errors.New("task plugin digest mismatch")
		}
		return row.SourceHash, nil
	}
	source, err := plugins.Source(plugin.Meta.Key)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(source))), nil
}

func TaskProtocols(meta jsplugin.Meta, name string) []string {
	var names []string
	for _, protocol := range meta.Protocols {
		if len(protocol.Models) == 0 || slices.Contains(protocol.Models, name) {
			names = append(names, protocol.Name)
		}
	}
	if slices.ContainsFunc(meta.Routes, func(route jsplugin.Route) bool { return taskSubmitRoute(route, name) }) {
		names = append(names, "native")
	}
	return names
}

// Select a media protocol only from a single declared endpoint with a
// matching billing schema. Never infer it from the model name or plugin order.
func TaskTargetProtocol(input TaskPriceInput) string {
	if len(input.Rules) != 1 || len(input.Endpoints) != 1 || input.Ordinary {
		return ""
	}
	fields := input.Rules[0].Fields
	_, video := fields["seconds"]
	video = video || fields["tokens"].Unit == "token" && billingexpr.UsedUsageKeys(input.Rules[0].Expr)["tokens"]
	_, image := fields["image_count"]
	if video == image {
		return ""
	}
	switch input.Endpoints[0] {
	case "openai-video":
		if video {
			return "openai_video"
		}
	case "image-generation":
		if image {
			return "openai_image"
		}
	}
	return ""
}

func taskTargetProtocols(protocols []string, target string) []string {
	if target == "" {
		return protocols
	}
	var matches []string
	for _, p := range protocols {
		if p == target {
			matches = append(matches, p)
		}
	}
	return matches
}

// Multiple installed plugins may declare the same model. Only the channel's
// sole explicit binding may resolve that ambiguity.
func TaskBoundCandidate(g *jsplugin.RoutingGeneration, ch *model.Channel, name string) string {
	if ch == nil {
		return ""
	}
	settings, ok := taskChannelSetting(ch)
	if !ok {
		return ""
	}
	key := ""
	for _, candidate := range g.PluginsByModel(name) {
		if settings.BindsTaskPlugin(candidate.Meta.Key) {
			if key != "" {
				return ""
			}
			key = candidate.Meta.Key
		}
	}
	return key
}

func taskSubmitRoute(route jsplugin.Route, name string) bool {
	return (route.Type == jsplugin.RouteTypeSubmit || route.Type == jsplugin.RouteTypeDynamic) &&
		(len(route.Models) == 0 || slices.Contains(route.Models, name))
}

// A manifest alone does not prove that a submit handler is installed. Check
// the same generation and model index that the request middleware will use.
func TaskSubmitRouteReady(g *jsplugin.RoutingGeneration, key, name, protocol string) bool {
	if protocol == "native" {
		return slices.ContainsFunc(g.Routes(), func(binding jsplugin.RouteBinding) bool {
			return binding.Plugin.Meta.Key == key && taskSubmitRoute(binding.Route, name)
		})
	}
	definition, ok := jsplugin.HostProtocol(protocol)
	if !ok {
		return false
	}
	found := false
	for _, operation := range definition.Operations {
		if operation.ModelField == "" {
			continue
		}
		for _, method := range operation.Methods {
			candidates := g.LookupEndpointCandidates(method, operation.Path, name)
			if !slices.ContainsFunc(candidates, func(b jsplugin.ProtocolBinding) bool {
				return b.Protocol == protocol && b.Plugin.Meta.Key == key
			}) {
				return false
			}
			found = true
		}
	}
	return found
}

func taskChannelSetting(ch *model.Channel) (dto.ChannelSettings, bool) {
	var s dto.ChannelSettings
	if ch.Setting != nil && *ch.Setting != "" && common.UnmarshalJsonStr(*ch.Setting, &s) != nil {
		return s, false
	}
	return s, true
}

func TaskChannelMatches(input TaskPriceInput, up operation_setting.UpstreamPriceSyncUpstream, ch *model.Channel) bool {
	if ch.Id != input.ChannelID || input.UpstreamID != up.ID {
		return false
	}
	for _, binding := range operation_setting.UpstreamPriceSyncChannels() {
		if binding.ChannelID != input.ChannelID {
			continue
		}
		if binding.UpstreamID != "" && binding.UpstreamID != up.ID || binding.UpstreamGroup != input.Group {
			return false
		}
		return len(ch.GetGroups()) == 1 && strings.TrimRight(ch.GetBaseURL(), "/") == up.BaseURL &&
			(ch.GetModelMapping() == "" || ch.GetModelMapping() == "{}")
	}
	return false
}

func taskRuleValid(rule TaskRule, schema map[string]jsplugin.UsageFieldSchema, relays bool) bool {
	return billing_setting.TaskExprCompatible(rule.Expr, schema) &&
		billing_setting.TaskPriceExpr(rule.Expr, true, relays) &&
		billing_setting.SmokeTestTaskExpr(rule.Expr, schema) == nil
}

// Compare both the persisted snapshot and the live resolver. A plugin price
// takes precedence over the model price even when the latter looks identical.
func taskPriceCurrent(entry model.ModelPricingEntry, plugin, name, expr string, relays bool) bool {
	live, override, valid := billing_setting.ResolveTaskBillingExpr(plugin, name, "")
	if !valid || live != expr || !billing_setting.TaskPriceExpr(live, override, relays) {
		return false
	}
	overrides, _ := entry.Configured[billing_setting.PluginBillingExprOption].(map[string]any)
	if price, exists := overrides[plugin]; exists {
		return override && price == expr
	}
	return !override && entry.Effective["billing_setting.billing_mode"] == "tiered_expr" &&
		entry.Effective["billing_setting.billing_expr"] == expr
}

func CheckTaskPrice(input TaskPriceInput, entry model.ModelPricingEntry) TaskPriceResult {
	return inspectTaskPrice(input, entry, false)
}

// Review a new grant independently from a previous suspended grant.
func InspectTaskCandidate(input TaskPriceInput, entry model.ModelPricingEntry) TaskPriceResult {
	return inspectTaskPrice(input, entry, true)
}
func inspectTaskPrice(input TaskPriceInput, entry model.ModelPricingEntry, candidate bool) (r TaskPriceResult) {
	r.Input = input
	r.State = "unknown"
	if input.Model == "" || len(input.Model) > 191 || input.Model != strings.TrimSpace(input.Model) || strings.ContainsAny(input.Model, ",\r\n") ||
		input.Group == "" || len(input.Group) > 191 || len(input.Rules) == 0 || len(input.Rules) > 32 {
		return
	}
	up, ok := TaskSource(input.UpstreamID)
	if !ok {
		return
	}
	policy, err := model.GetPriceSyncTaskPolicy(TaskScope(up.ID, input.Group, input.Model))
	if err != nil {
		return
	}
	if candidate && policy.GrantRevision > 0 {
		policy = model.PriceSyncTaskPolicy{}
	}
	r.Managed = policy.Scope != ""
	r.Automatic = policy.GrantRevision > 0
	r.Policy = policy
	r.Version = entry.Version
	var channelSetting dto.ChannelSettings
	if input.ChannelID != 0 {
		ch, err := model.GetChannelById(input.ChannelID, false)
		if err != nil || !TaskChannelMatches(input, up, ch) {
			return
		}
		channelSetting, ok = taskChannelSetting(ch)
		if !ok {
			return
		}
		r.Channel = ch
		if ch.Type != constant.ChannelTypeNewAPI {
			r.State = "protocol_mismatch"
			return
		}
	} else if !input.InspectOnly && (!up.AutoCreate || slices.Contains(up.ExcludedGroups, input.Group) || input.Group == "auto") {
		return
	}
	if input.ChannelID == 0 {
		tmpl := operation_setting.UpstreamPriceSyncAutoChannel{Type: constant.ChannelTypeNewAPI}
		if up.AutoChannel != nil {
			tmpl = *up.AutoChannel
		} else {
			common.OptionMapRWMutex.RLock()
			raw := common.OptionMap[operation_setting.UpstreamPriceSyncAutoChannelOptionKey]
			common.OptionMapRWMutex.RUnlock()
			if raw != "" && common.UnmarshalJsonStr(raw, &tmpl) != nil {
				return
			}
		}
		channelType := tmpl.Type
		if override, ok := tmpl.GroupTypes[input.Group]; ok {
			channelType = override
		}
		if channelType != constant.ChannelTypeNewAPI {
			r.State = "protocol_mismatch"
			return
		}
	}
	r.Contracts = map[string]string{}
	for _, rule := range input.Rules {
		if _, exists := r.Contracts[rule.Branch]; exists || len(rule.Branch) > 128 {
			r.State = "invalid_rule"
			return
		}
		if r.RuleHashes == nil {
			r.RuleHashes = make(map[string]string, len(input.Rules))
		}
		r.RuleHashes[rule.Branch] = TaskDigest(rule.Expr)
		r.Contracts[rule.Branch] = taskContract(rule, input)
		if len(input.Rules) == 1 && r.Contracts[rule.Branch] != "" {
			r.Adapter = TaskAdapterFor(input.Model, rule)
		}
	}
	r.BillingKinds = taskBillingKinds(input.Rules, r.Contracts)
	generation := jsplugin.DefaultRegistry.Generation()
	candidates := generation.PluginsByModel(input.Model)
	r.Plugin = policy.Plugin
	if !r.Managed {
		switch len(candidates) {
		case 0:
			if alias, found := model.ResolveTaskModelAlias(generation, input.Model); found {
				r.Plugin = alias.PluginKey
				r.State = "alias_review"
			} else {
				r.State = "plugin_missing"
			}
			return
		case 1:
			r.Plugin = candidates[0].Meta.Key
		default:
			r.Plugin = TaskBoundCandidate(generation, r.Channel, input.Model)
			if r.Plugin == "" || len(input.Rules) != 1 {
				r.State = "branch_ambiguous"
				return
			}
		}
	} else if !policy.Enabled {
		r.State = "stopped"
		return
	}
	// A previous channel's failure must not delist a replacement channel.
	if r.Managed && ((policy.VerifiedChannel != 0 && policy.VerifiedChannel != input.ChannelID) ||
		(policy.BoundChannel != 0 && policy.BoundChannel != input.ChannelID)) {
		r.State = "binding_required"
		return
	}
	if r.Managed && policy.AddressHash != TaskDigest(up.BaseURL) {
		r.State = "verification_required"
		return
	}
	if policy.RequiresReview() {
		r.State = "verification_required"
		// A plain HTTP 404 can also come from a proxy or a missing route.
		r.Unsafe = policy.JobState != "image_submit_404" && policy.VerifiedChannel != 0 &&
			channelSetting.BindsTaskPlugin(policy.Plugin)
		r.Issues = []string{policy.JobState}
		return
	}
	branch := policy.Branch
	if !r.Managed && len(input.Rules) > 1 {
		// Never pick a branch by order, by price, or by the number of matches.
		r.State = "branch_ambiguous"
		plugin := candidates[0]
		if !plugin.Meta.HasTaskPart() || !plugin.Meta.SupportsUpstream(jsplugin.UpstreamKindNewAPI) {
			r.State = "protocol_mismatch"
			return
		}
		r.SHA256, err = TaskPluginDigest(plugin)
		if err != nil {
			r.State = "unknown"
			return
		}
		r.PluginVersion = plugin.Meta.Version
		r.Protocols = TaskProtocols(plugin.Meta, input.Model)
		r.BranchIssues = map[string][]string{}
		schema, _ := plugin.Meta.UsageForModel(input.Model)
		for _, rule := range input.Rules {
			if issues := TaskFieldIssues(rule, schema); len(issues) > 0 {
				r.BranchIssues[rule.Branch] = issues
			} else if r.Contracts[rule.Branch] == "" || !taskRuleValid(rule, schema, plugin.Meta.RelaysModel(input.Model)) {
				r.BranchIssues[rule.Branch] = []string{"invalid_rule"}
			}
		}
		return
	}
	if !r.Managed && len(input.Rules) == 1 {
		branch = input.Rules[0].Branch
	}
	r.Branch = branch
	pos := slices.IndexFunc(input.Rules, func(rule TaskRule) bool { return rule.Branch == branch })
	if pos < 0 {
		r.State = "branch_ambiguous"
		return
	}
	r.Rule = input.Rules[pos]
	r.PriceHash = model.TaskPriceHash(r.Rule.Expr)
	if r.Contracts[branch] == "" {
		r.State = "invalid_rule"
		return
	}
	expectedContract := r.Contracts[branch]
	if policy.GrantRevision > 0 {
		expectedContract = AutomaticTaskContract(expectedContract)
	}
	if r.Managed && policy.Contract != expectedContract {
		r.State = "verification_required"
		return
	}
	var channelHash string
	if ch := r.Channel; ch != nil {
		channelHash = TaskDigest([]any{ch.Id, ch.Type, ch.Status, ch.Models, ch.Group, ch.GetBaseURL(), ch.GetModelMapping(), ch.Setting})
	}
	r.Plan = TaskDigest([]any{policy.Scope, policy.Revision, entry.Version, r.PriceHash, input.ChannelID, channelHash, policy.Digest, policy.Contract})
	plugin, found := generation.Get(r.Plugin)
	if !found {
		r.State = "plugin_missing"
		if !r.Managed || !policy.Install {
			return
		}
		if setting.IsTaskPluginFactoryDisabled(policy.Plugin) {
			r.State = "stopped"
			return
		}
		installed, err := model.ListTaskPluginVersions(policy.Plugin)
		if err != nil {
			r.State = "unknown"
			return
		}
		if len(installed) > 0 {
			r.State = "stopped"
			return
		}
		r.State = "prepare"
		if policy.JobState != "" {
			r.Issues = []string{policy.JobState}
		}
		return
	}
	if !slices.Contains(plugin.Meta.Models, input.Model) || !plugin.Meta.HasTaskPart() || !plugin.Meta.SupportsUpstream(jsplugin.UpstreamKindNewAPI) {
		r.State = "protocol_mismatch"
		return
	}
	r.PluginVersion = plugin.Meta.Version
	r.Protocols = taskTargetProtocols(TaskProtocols(plugin.Meta, input.Model), TaskTargetProtocol(input))
	if len(r.Protocols) == 0 {
		r.State = "protocol_mismatch"
		return
	}
	r.SHA256, err = TaskPluginDigest(plugin)
	if err != nil {
		return
	}
	if r.Managed && (policy.Digest != r.SHA256 || policy.Version != r.PluginVersion || !slices.Contains(r.Protocols, policy.Protocol)) {
		r.State = "verification_required"
		return
	}
	if r.Managed && !TaskSubmitRouteReady(generation, r.Plugin, input.Model, policy.Protocol) {
		r.State = "protocol_mismatch"
		return
	}
	schema, _ := plugin.Meta.UsageForModel(input.Model)
	r.Issues = TaskFieldIssues(r.Rule, schema)
	if len(r.Issues) > 0 {
		r.State = "usage_mismatch"
		// A candidate or a manually unbound plugin does not own the live listing.
		r.Unsafe = r.Managed && policy.VerifiedChannel > 0 &&
			policy.VerifiedChannel == input.ChannelID && channelSetting.BindsTaskPlugin(r.Plugin)
		return
	}
	if !taskRuleValid(r.Rule, schema, plugin.Meta.RelaysModel(input.Model)) {
		r.State = "invalid_rule"
		return
	}
	if !r.Managed {
		r.State = "approval_required"
		if r.Channel != nil && !channelSetting.BindsTaskPlugin(r.Plugin) {
			r.State = "binding_required"
		} else if r.Channel != nil && len(r.Protocols) == 1 && !input.InspectOnly &&
			TaskSubmitRouteReady(generation, r.Plugin, input.Model, r.Protocols[0]) {
			r.PriceCurrent = taskPriceCurrent(entry, r.Plugin, input.Model, r.Rule.Expr, plugin.Meta.RelaysModel(input.Model))
		}
		return
	}
	if r.Channel == nil {
		if !policy.Bind {
			r.State = "binding_required"
			return
		}
		r.State = "candidate"
		return
	}
	ch := r.Channel
	bound := channelSetting.BindsTaskPlugin(r.Plugin)
	if !bound && (!policy.Bind || policy.BoundChannel != 0 || policy.VerifiedChannel != 0) {
		r.State = "binding_required"
		return
	}
	// Adding a driver can change routing for other models already on sale.
	if !bound {
		if len(channelSetting.TaskExtendPluginKeys) >= 32 {
			r.State = "binding_limit"
			return
		}
		for _, name := range ch.GetModels() {
			if name != input.Model && slices.Contains(plugin.Meta.Models, name) {
				r.State = "route_conflict"
				return
			}
		}
	}
	for _, other := range candidates {
		if other.Meta.Key != r.Plugin && channelSetting.BindsTaskPlugin(other.Meta.Key) {
			r.State = "branch_ambiguous"
			return
		}
	}
	overrides, _ := entry.Configured[billing_setting.PluginBillingExprOption].(map[string]any)
	existing, _ := overrides[r.Plugin].(string)
	if existing != policy.LastExpr {
		r.State = "price_conflict"
		return
	}
	if existing != r.Rule.Expr {
		// Overrides are global. Do not change an unrelated seller's actual rate.
		var sellers []model.Channel
		if err := model.DB.Select("id", "type", "setting", "models").Where("id <> ?", ch.Id).Find(&sellers).Error; err != nil {
			return
		}
		for _, seller := range sellers {
			if !slices.Contains(seller.GetModels(), input.Model) {
				continue
			}
			s, valid := taskChannelSetting(&seller)
			if !valid || s.BindsTaskPlugin(r.Plugin) || slices.Contains(plugin.Meta.ChannelTypes, seller.Type) {
				r.State = "price_conflict"
				return
			}
		}
		next := map[string]any{}
		maps.Copy(next, overrides)
		next[r.Plugin] = r.Rule.Expr
		draft := maps.Clone(entry.Configured)
		if draft == nil {
			draft = model.PricingValues{}
		}
		draft[billing_setting.PluginBillingExprOption] = next
		if err := model.ValidateModelPricing(input.Model, draft); err != nil {
			r.State = "invalid_rule"
			return
		}
		r.Change = model.ModelPricingChange{ModelName: input.Model, ExpectedVersion: entry.Version, Pricing: draft}
		r.State = "price"
		return
	}
	effective, override, valid := billing_setting.ResolveTaskBillingExpr(r.Plugin, input.Model, "")
	if !valid || !override || effective != r.Rule.Expr {
		return
	}
	r.State = "publish"
	if bound && policy.VerifiedChannel == ch.Id && slices.Contains(ch.GetModels(), input.Model) {
		r.State = "synced"
	}
	return
}
