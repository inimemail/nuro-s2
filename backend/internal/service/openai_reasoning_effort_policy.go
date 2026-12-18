package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	maxReasoningEffortMappings        = 64
	maxReasoningEffortValueLen        = 64
	maxReasoningEffortModelLen        = 200
	maxRequestedReasoningEffortLogLen = 20

	// ReasoningEffortOverLimitDowngrade rewrites values above the ceiling.
	ReasoningEffortOverLimitDowngrade = "downgrade"
	// ReasoningEffortOverLimitDeny rejects the request when the ceiling is exceeded.
	ReasoningEffortOverLimitDeny = "deny"
)

var openAIReasoningEffortValues = []string{"minimal", "low", "medium", "high", "xhigh", "max"}
var anthropicReasoningEffortValues = []string{"low", "medium", "high", "xhigh", "max"}

func normalizeReasoningEffortMappingSource(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "none") {
		return "none"
	}
	return NormalizeMaxReasoningEffort(raw)
}

type openAIReasoningEffortPolicyContextKey struct{}
type requestedReasoningEffortContextKey struct{}

type openAIReasoningEffortPolicy struct {
	maxEffort string
	overLimit string
	mappings  []ReasoningEffortMapping
}

// ReasoningEffortOverLimitError is returned when a group policy is set to deny
// requests whose explicit reasoning effort exceeds the ceiling.
type ReasoningEffortOverLimitError struct {
	Requested string
	Max       string
}

func (e *ReasoningEffortOverLimitError) Error() string {
	if e == nil {
		return "reasoning effort exceeds this group's limit"
	}
	requested := strings.TrimSpace(e.Requested)
	max := strings.TrimSpace(e.Max)
	if requested == "" && max == "" {
		return "reasoning effort exceeds this group's limit"
	}
	if requested == "" {
		return fmt.Sprintf("reasoning effort exceeds this group's limit of %q", max)
	}
	if max == "" {
		return fmt.Sprintf("reasoning effort %q exceeds this group's limit", requested)
	}
	return fmt.Sprintf("reasoning effort %q exceeds this group's limit of %q", requested, max)
}

// NormalizeMaxReasoningEffort validates and canonicalizes a group policy value.
// Empty means that the group does not impose a ceiling.
func NormalizeMaxReasoningEffort(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.NewReplacer("-", "", "_", "", " ", "").Replace(value)
	switch value {
	case "":
		return ""
	case "minimal":
		return "minimal"
	case "low":
		return "low"
	case "medium":
		return "medium"
	case "high":
		return "high"
	case "xhigh", "extrahigh":
		return "xhigh"
	case "max":
		return "max"
	default:
		return ""
	}
}

func reasoningEffortValuesForPlatform(platform string) []string {
	switch platform {
	case PlatformOpenAI, PlatformComposite:
		return openAIReasoningEffortValues
	case PlatformAnthropic:
		return anthropicReasoningEffortValues
	default:
		return nil
	}
}

func normalizeMaxReasoningEffortForPlatform(platform, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}

	allowedValues := reasoningEffortValuesForPlatform(platform)
	if len(allowedValues) == 0 {
		return "", fmt.Errorf(
			"reasoning effort policy is only supported for platforms %q, %q, and %q",
			PlatformAnthropic,
			PlatformOpenAI,
			PlatformComposite,
		)
	}

	value := NormalizeMaxReasoningEffort(raw)
	for _, allowed := range allowedValues {
		if value == allowed {
			return value, nil
		}
	}
	return "", fmt.Errorf(
		"reasoning effort %q is not supported for platform %q; allowed values: %s",
		raw,
		platform,
		strings.Join(allowedValues, ", "),
	)
}

// NormalizeMaxReasoningEffortOverLimit canonicalizes the over-limit action.
// Empty means the historical default: automatically downgrade to the ceiling.
func NormalizeMaxReasoningEffortOverLimit(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ReasoningEffortOverLimitDowngrade:
		return ReasoningEffortOverLimitDowngrade
	case ReasoningEffortOverLimitDeny:
		return ReasoningEffortOverLimitDeny
	default:
		return ""
	}
}

func normalizeMaxReasoningEffortOverLimitForPlatform(platform, raw string) (string, error) {
	value := NormalizeMaxReasoningEffortOverLimit(raw)
	if value == "" {
		return "", fmt.Errorf(
			"reasoning effort over-limit action %q is not supported; allowed values: %s, %s",
			raw,
			ReasoningEffortOverLimitDowngrade,
			ReasoningEffortOverLimitDeny,
		)
	}
	if value == ReasoningEffortOverLimitDowngrade {
		return value, nil
	}
	if len(reasoningEffortValuesForPlatform(platform)) == 0 {
		return "", fmt.Errorf(
			"reasoning effort policy is only supported for platforms %q, %q, and %q",
			PlatformAnthropic,
			PlatformOpenAI,
			PlatformComposite,
		)
	}
	return value, nil
}

func reasoningEffortRank(raw string) (int, bool) {
	switch NormalizeMaxReasoningEffort(raw) {
	case "minimal":
		return 1, true
	case "low":
		return 2, true
	case "medium":
		return 3, true
	case "high":
		return 4, true
	case "xhigh":
		return 5, true
	case "max":
		return 6, true
	default:
		return 0, false
	}
}

func normalizeReasoningEffortMatchType(matchType, model string) (string, error) {
	model = strings.TrimSpace(model)
	matchType = strings.ToLower(strings.TrimSpace(matchType))
	if model == "" {
		return "", nil
	}
	switch matchType {
	case "", domain.ReasoningEffortMatchExact:
		return domain.ReasoningEffortMatchExact, nil
	case domain.ReasoningEffortMatchPrefix:
		return domain.ReasoningEffortMatchPrefix, nil
	case domain.ReasoningEffortMatchSuffix:
		return domain.ReasoningEffortMatchSuffix, nil
	default:
		return "", fmt.Errorf("invalid match_type %q", matchType)
	}
}

func reasoningEffortMappingDuplicateKey(from, matchType, model string) string {
	return from + "\x00" + matchType + "\x00" + strings.ToLower(strings.TrimSpace(model))
}

func requestModelMatchesReasoningEffortMapping(requestModel, matchType, mappingModel string) bool {
	scope := strings.ToLower(strings.TrimSpace(mappingModel))
	req := strings.ToLower(strings.TrimSpace(requestModel))
	switch matchType {
	case "":
		return true
	case domain.ReasoningEffortMatchExact:
		return scope != "" && scope == req
	case domain.ReasoningEffortMatchPrefix:
		return scope != "" && req != "" && strings.HasPrefix(req, scope)
	case domain.ReasoningEffortMatchSuffix:
		return scope != "" && req != "" && strings.HasSuffix(req, scope)
	default:
		return false
	}
}

func selectReasoningEffortMapping(mappings []ReasoningEffortMapping, from, requestModel string) (ReasoningEffortMapping, bool) {
	type candidate struct {
		mapping       ReasoningEffortMapping
		matchStrength int
		patternLen    int
		index         int
	}
	candidates := make([]candidate, 0, len(mappings))
	for i, mapping := range mappings {
		if normalizeReasoningEffortMappingSource(mapping.From) != from {
			continue
		}
		model := strings.TrimSpace(mapping.Model)
		matchType, err := normalizeReasoningEffortMatchType(mapping.MatchType, model)
		if err != nil {
			continue
		}
		if !requestModelMatchesReasoningEffortMapping(requestModel, matchType, model) {
			continue
		}
		strength := 1
		patternLen := 0
		switch matchType {
		case domain.ReasoningEffortMatchExact:
			strength = 3
		case domain.ReasoningEffortMatchPrefix, domain.ReasoningEffortMatchSuffix:
			strength = 2
			patternLen = len(strings.ToLower(model))
		}
		candidates = append(candidates, candidate{
			mapping:       mapping,
			matchStrength: strength,
			patternLen:    patternLen,
			index:         i,
		})
	}
	if len(candidates) == 0 {
		return ReasoningEffortMapping{}, false
	}
	best := candidates[0]
	for _, item := range candidates[1:] {
		if item.matchStrength != best.matchStrength {
			if item.matchStrength > best.matchStrength {
				best = item
			}
			continue
		}
		if item.patternLen != best.patternLen {
			if item.patternLen > best.patternLen {
				best = item
			}
			continue
		}
		if item.index < best.index {
			best = item
		}
	}
	return best.mapping, true
}

// NormalizeReasoningEffortMappings validates group mapping rules against the
// fixed effort values supported by OpenAI routes. Optional model scopes are
// canonicalized to exact/prefix/suffix match; empty type and model keep the
// global all-models rule.
func NormalizeReasoningEffortMappings(platform string, raw []ReasoningEffortMapping) ([]ReasoningEffortMapping, error) {
	if len(raw) > maxReasoningEffortMappings {
		return nil, fmt.Errorf("reasoning effort mappings cannot exceed %d entries", maxReasoningEffortMappings)
	}

	normalized := make([]ReasoningEffortMapping, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for i, mapping := range raw {
		from := normalizeReasoningEffortMappingSource(mapping.From)
		to := NormalizeMaxReasoningEffort(mapping.To)
		if from == "" || to == "" {
			return nil, fmt.Errorf("reasoning effort mapping %d contains an empty or unknown value", i+1)
		}
		if len(from) > maxReasoningEffortValueLen || len(to) > maxReasoningEffortValueLen {
			return nil, fmt.Errorf("reasoning effort mapping %d values cannot exceed %d characters", i+1, maxReasoningEffortValueLen)
		}
		if from != "none" {
			if _, err := normalizeMaxReasoningEffortForPlatform(platform, from); err != nil {
				return nil, fmt.Errorf("reasoning effort mapping %d source: %w", i+1, err)
			}
		} else if len(reasoningEffortValuesForPlatform(platform)) == 0 {
			return nil, fmt.Errorf("reasoning effort mapping %d source is not supported for platform %q", i+1, platform)
		}
		if _, err := normalizeMaxReasoningEffortForPlatform(platform, to); err != nil {
			return nil, fmt.Errorf("reasoning effort mapping %d target: %w", i+1, err)
		}
		model := strings.TrimSpace(mapping.Model)
		if len(model) > maxReasoningEffortModelLen {
			return nil, fmt.Errorf("reasoning effort mapping %d model cannot exceed %d characters", i+1, maxReasoningEffortModelLen)
		}
		matchType, err := normalizeReasoningEffortMatchType(mapping.MatchType, model)
		if err != nil {
			return nil, fmt.Errorf("reasoning effort mapping %d: %w", i+1, err)
		}
		key := reasoningEffortMappingDuplicateKey(from, matchType, model)
		if _, exists := seen[key]; exists {
			if model == "" {
				return nil, fmt.Errorf("duplicate reasoning effort mapping source %q", from)
			}
			return nil, fmt.Errorf("duplicate reasoning effort mapping source %q for %s model %q", from, matchType, strings.ToLower(model))
		}
		seen[key] = struct{}{}
		normalized = append(normalized, ReasoningEffortMapping{
			From:      from,
			To:        to,
			MatchType: matchType,
			Model:     model,
		})
	}
	return normalized, nil
}

// WithRequestedReasoningEffort stores the client-requested effort captured from
// the inbound body before group policy or model-family remapping.
func WithRequestedReasoningEffort(ctx context.Context, effort string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	effort = normalizeRequestedReasoningEffortLogValue(effort)
	if effort == "" {
		return ctx
	}
	return context.WithValue(ctx, requestedReasoningEffortContextKey{}, effort)
}

func normalizeRequestedReasoningEffortLogValue(effort string) string {
	effort = strings.TrimSpace(effort)
	runes := []rune(effort)
	if len(runes) > maxRequestedReasoningEffortLogLen {
		effort = string(runes[:maxRequestedReasoningEffortLogLen])
	}
	return effort
}

// RequestedReasoningEffortFromContext returns the inbound requested effort bound
// to ctx, or nil when none was captured.
func RequestedReasoningEffortFromContext(ctx context.Context) *string {
	if ctx == nil {
		return nil
	}
	value, ok := ctx.Value(requestedReasoningEffortContextKey{}).(string)
	if !ok {
		return nil
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

// ExtractOpenAIReasoningEffort returns the explicit client value from OpenAI
// request shapes or the Anthropic Messages output_config bridge.
func ExtractOpenAIReasoningEffort(body []byte) string {
	if effort := latestResponsesRequestedEffort(body); effort != "" {
		return effort
	}
	for _, path := range []string{"reasoning.effort", "reasoning_effort", "output_config.effort"} {
		field := gjson.GetBytes(body, path)
		if field.Exists() && field.Type == gjson.String {
			if value := strings.TrimSpace(field.String()); value != "" {
				return value
			}
		}
	}
	return ""
}

// applyOpenAIReasoningEffortPolicyForWS applies the group policy before account
// or channel model mapping and returns the original client value for usage logs.
// Follow-up response.create frames may omit model, so the established session
// model is inserted before evaluating model-scoped rules.
func applyOpenAIReasoningEffortPolicyForWS(body []byte, requestModel string, group *Group) ([]byte, string, error) {
	requested := ExtractOpenAIReasoningEffort(body)
	if group == nil {
		return body, requested, nil
	}
	originalModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	requestModel = strings.TrimSpace(requestModel)
	policyBody := body
	if requestModel != "" && requestModel != originalModel {
		var err error
		policyBody, err = sjson.SetBytes(policyBody, "model", requestModel)
		if err != nil {
			return body, requested, err
		}
	}
	result, _, err := ApplyOpenAIReasoningEffortPolicyWithAction(
		policyBody,
		group.MaxReasoningEffort,
		group.ReasoningEffortMappings,
		group.MaxReasoningEffortOverLimit,
	)
	if err != nil {
		return body, requested, err
	}
	if originalModel != "" && originalModel != requestModel {
		result, err = sjson.SetBytes(result, "model", originalModel)
		if err != nil {
			return body, requested, err
		}
	}
	return result, requested, nil
}

// WithOpenAIReasoningEffortPolicy binds a group policy to a request after its
// concrete target platform has been resolved to OpenAI. The policy is copied so
// retries and asynchronous forwarding cannot observe later slice mutations.
func WithOpenAIReasoningEffortPolicy(ctx context.Context, maxEffort string, mappings []ReasoningEffortMapping, overLimit string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	policy := openAIReasoningEffortPolicy{
		maxEffort: maxEffort,
		overLimit: overLimit,
		mappings:  append([]ReasoningEffortMapping(nil), mappings...),
	}
	return context.WithValue(ctx, openAIReasoningEffortPolicyContextKey{}, policy)
}

// ApplyOpenAIReasoningEffortPolicyFromContext applies a policy previously bound
// to the request. An unbound request is returned byte-for-byte unchanged.
func ApplyOpenAIReasoningEffortPolicyFromContext(ctx context.Context, body []byte) ([]byte, bool, error) {
	if ctx == nil {
		return body, false, nil
	}
	policy, ok := ctx.Value(openAIReasoningEffortPolicyContextKey{}).(openAIReasoningEffortPolicy)
	if !ok {
		return body, false, nil
	}
	return ApplyOpenAIReasoningEffortPolicyWithAction(body, policy.maxEffort, policy.mappings, policy.overLimit)
}

func mapReasoningEffort(raw string, mappings []ReasoningEffortMapping, requestModel string) (string, bool) {
	value := strings.TrimSpace(raw)
	canonical := normalizeReasoningEffortMappingSource(value)
	if canonical == "" {
		return value, false
	}
	mapping, ok := selectReasoningEffortMapping(mappings, canonical, requestModel)
	if !ok {
		return value, false
	}
	return strings.TrimSpace(mapping.To), true
}

func sanitizeGroupReasoningEffortPolicy(group *Group) {
	if group == nil {
		return
	}
	maxEffort, maxErr := normalizeMaxReasoningEffortForPlatform(group.Platform, group.MaxReasoningEffort)
	mappings, mappingsErr := NormalizeReasoningEffortMappings(group.Platform, group.ReasoningEffortMappings)
	overLimit := NormalizeMaxReasoningEffortOverLimit(group.MaxReasoningEffortOverLimit)
	if maxErr != nil {
		maxEffort = ""
	}
	if mappingsErr != nil {
		mappings = []ReasoningEffortMapping{}
	}
	if overLimit == "" || (group.Platform != PlatformAnthropic && group.Platform != PlatformOpenAI && group.Platform != PlatformComposite) {
		overLimit = ReasoningEffortOverLimitDowngrade
	}
	group.MaxReasoningEffort = maxEffort
	group.MaxReasoningEffortOverLimit = overLimit
	group.ReasoningEffortMappings = mappings
}

// ApplyOpenAIReasoningEffortPolicy applies one mapping (optionally scoped to
// the request model by exact name, prefix, or suffix) and then either caps
// known effort levels or rejects the request when the group is configured to
// deny values above the ceiling. Omitted values remain untouched so upstream
// defaults stay in control.
func ApplyOpenAIReasoningEffortPolicyWithAction(body []byte, maxEffort string, mappings []ReasoningEffortMapping, overLimit string) ([]byte, bool, error) {
	return applyOpenAIReasoningEffortPolicyWithModel(body, "", maxEffort, mappings, overLimit)
}

func ApplyOpenAIReasoningEffortPolicyForModelWithAction(body []byte, model, maxEffort string, mappings []ReasoningEffortMapping, overLimit string) ([]byte, bool, error) {
	return applyOpenAIReasoningEffortPolicyWithModel(body, model, maxEffort, mappings, overLimit)
}

func applyOpenAIReasoningEffortPolicyWithModel(body []byte, modelOverride, maxEffort string, mappings []ReasoningEffortMapping, overLimit string) ([]byte, bool, error) {
	maxRank, hasMax := reasoningEffortRank(maxEffort)
	if len(body) == 0 || (!hasMax && len(mappings) == 0) {
		return body, false, nil
	}
	deny := hasMax && NormalizeMaxReasoningEffortOverLimit(overLimit) == ReasoningEffortOverLimitDeny
	canonicalMax := NormalizeMaxReasoningEffort(maxEffort)

	requestModel := strings.TrimSpace(modelOverride)
	if requestModel == "" {
		requestModel = strings.TrimSpace(gjson.GetBytes(body, "model").String())
	}
	if openai.GPT63ModelID(requestModel) != "" && canonicalMax == "minimal" {
		canonicalMax = "low"
		maxRank, hasMax = reasoningEffortRank(canonicalMax)
	}
	result := body
	changed := false
	paths := []string{"reasoning.effort", "reasoning_effort", "output_config.effort"}
	// GPT-6.3 also supports persistent effort, handled below.
	if openai.GPT63ModelID(requestModel) == "" {
		if idx, _ := activeResponsesEffort(body, requestModel); idx >= 0 {
			paths = append(paths, fmt.Sprintf("input.%d.reasoning.effort", idx))
		}
	}
	for _, path := range paths {
		field := gjson.GetBytes(result, path)
		if !field.Exists() || field.Type != gjson.String {
			continue
		}
		original := strings.TrimSpace(field.String())
		if original == "" {
			continue
		}

		effective, _ := mapReasoningEffort(original, mappings, requestModel)
		if currentRank, recognized := reasoningEffortRank(effective); recognized {
			effective = NormalizeMaxReasoningEffort(effective)
			if hasMax && currentRank > maxRank {
				if deny {
					return body, false, &ReasoningEffortOverLimitError{Requested: effective, Max: canonicalMax}
				}
				effective = canonicalMax
			}
		}
		if effective == original {
			continue
		}

		updated, err := sjson.SetBytes(result, path, effective)
		if err != nil {
			continue
		}
		result = updated
		changed = true
	}
	if capped, didChange, err := applyGPT63ConfigurationPolicy(result, requestModel, canonicalMax, maxRank, hasMax, deny, mappings); err != nil {
		return body, false, err
	} else if didChange {
		result = capped
		changed = true
	}
	return result, changed, nil
}

func applyGPT63ConfigurationPolicy(body []byte, model, maxEffort string, maxRank int, hasMax, deny bool, mappings []ReasoningEffortMapping) ([]byte, bool, error) {
	if openai.GPT63ModelID(model) == "" {
		return body, false, nil
	}
	changed := false
	result := body
	capPersistent := func(path string, requestIndex int) error {
		if !hasMax {
			return nil
		}
		hasPersistentObject := gjson.GetBytes(result, path).IsObject()
		effortPath := "reasoning.effort"
		if requestIndex >= 0 {
			effortPath = fmt.Sprintf("input.%d.reasoning.effort", requestIndex)
		}
		if !hasPersistentObject && !isGPT63PersistentEffort(gjson.GetBytes(result, effortPath).String()) {
			return nil
		}
		if deny {
			return &ReasoningEffortOverLimitError{Requested: "persistent", Max: maxEffort}
		}
		updated := result
		var err error
		if hasPersistentObject {
			updated, err = sjson.DeleteBytes(result, path)
			if err != nil {
				return err
			}
		}
		parentPath := "reasoning.experimental"
		if requestIndex >= 0 {
			parentPath = fmt.Sprintf("input.%d.reasoning.experimental", requestIndex)
		}
		if hasPersistentObject && len(gjson.GetBytes(updated, parentPath).Map()) == 0 {
			updated, err = sjson.DeleteBytes(updated, parentPath)
			if err != nil {
				return err
			}
		}
		updated, err = sjson.SetBytes(updated, effortPath, maxEffort)
		if err != nil {
			return err
		}
		result = updated
		changed = true
		return nil
	}

	if err := capPersistent("reasoning.experimental.persistent", -1); err != nil {
		return body, false, err
	}
	lastIndex, lastEffort := latestGPT63ConfigurationEffort(result)
	if lastIndex >= 0 {
		persistentPath := fmt.Sprintf("input.%d.reasoning.experimental.persistent", lastIndex)
		if isGPT63PersistentEffort(lastEffort) || gjson.GetBytes(result, persistentPath).IsObject() {
			if err := capPersistent(persistentPath, lastIndex); err != nil {
				return body, false, err
			}
		} else {
			effort, _ := mapReasoningEffort(lastEffort, mappings, model)
			if currentRank, recognized := reasoningEffortRank(effort); hasMax && recognized && currentRank > maxRank {
				if deny {
					return body, false, &ReasoningEffortOverLimitError{Requested: effort, Max: maxEffort}
				}
				effort = maxEffort
			}
			if effort != lastEffort {
				updated, err := sjson.SetBytes(result, fmt.Sprintf("input.%d.reasoning.effort", lastIndex), effort)
				if err != nil {
					return body, false, err
				}
				result = updated
				changed = true
			}
		}
	}
	return result, changed, nil
}

func isGPT63PersistentEffort(effort string) bool {
	effort = strings.TrimSpace(effort)
	return strings.EqualFold(effort, "disabled") || strings.EqualFold(effort, "persistent")
}

func activeResponsesEffort(body []byte, model string) (int, string) {
	if openai.GPT63ModelID(model) != "" {
		return latestGPT63ConfigurationEffort(body)
	}
	idx, active, effort := 0, -1, ""
	if items := gjson.GetBytes(body, "input"); items.IsArray() {
		items.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").Str == "configuration_update" {
				val := strings.TrimSpace(item.Get("reasoning.effort").Str)
				if normalizeReasoningEffortMappingSource(val) != "" {
					active, effort = idx, val
				}
			}
			idx++
			return true
		})
	}
	return active, effort
}

func latestGPT63ConfigurationEffort(body []byte) (int, string) {
	input := gjson.GetBytes(body, "input")
	lastIndex, lastEffort := -1, ""
	if input.IsArray() {
		index := 0
		input.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").String() == "configuration_update" {
				effort := strings.TrimSpace(item.Get("reasoning.effort").String())
				if item.Get("reasoning.experimental.persistent").IsObject() ||
					isGPT63PersistentEffort(effort) || normalizeReasoningEffortMappingSource(effort) != "" ||
					strings.EqualFold(effort, "ultra") {
					lastIndex, lastEffort = index, effort
				}
			}
			index++
			return true
		})
	}
	return lastIndex, lastEffort
}

// ApplyOpenAIReasoningEffortPolicy preserves the legacy two-return API. New
// call sites that need deny errors should use ApplyOpenAIReasoningEffortPolicyWithAction.
func ApplyOpenAIReasoningEffortPolicy(body []byte, maxEffort string, mappings []ReasoningEffortMapping) ([]byte, bool) {
	result, changed, _ := ApplyOpenAIReasoningEffortPolicyWithAction(body, maxEffort, mappings, ReasoningEffortOverLimitDowngrade)
	return result, changed
}

// Keep bridge defaults unless the caller explicitly chose effort or disabled thinking.
func WithOpenAIReasoningEffortPolicyForMessages(ctx context.Context, body []byte, maxEffort string, mappings []ReasoningEffortMapping, overLimit string) context.Context {
	effort := gjson.GetBytes(body, "output_config.effort")
	if effort.Type != gjson.String || strings.TrimSpace(effort.String()) == "" {
		if gjson.GetBytes(body, "thinking.type").String() != "disabled" {
			maxEffort = ""
		}
		none := make([]ReasoningEffortMapping, 0, len(mappings))
		for _, mapping := range mappings {
			if normalizeReasoningEffortMappingSource(mapping.From) == "none" {
				none = append(none, mapping)
			}
		}
		mappings = none
	}
	return WithOpenAIReasoningEffortPolicy(ctx, maxEffort, mappings, overLimit)
}

// Group model-scoped rules refer to the client's model, before account mapping.
// Evaluate the converted effort but restore the concrete upstream model afterward.
func applyOpenAIMessagesReasoningEffortPolicy(ctx context.Context, body []byte, requestModel string, anthropicBody []byte) ([]byte, bool, error) {
	if ctx == nil {
		return body, false, nil
	}
	policy, ok := ctx.Value(openAIReasoningEffortPolicyContextKey{}).(openAIReasoningEffortPolicy)
	if !ok || (policy.maxEffort == "" && len(policy.mappings) == 0) {
		return body, false, nil
	}
	upstreamModel := gjson.GetBytes(body, "model").String()
	candidate := body
	var err error
	if requestModel != upstreamModel {
		candidate, err = sjson.SetBytes(candidate, "model", requestModel)
		if err != nil {
			return body, false, err
		}
	}
	// The converter maps Anthropic max to xhigh for generic upstream models.
	// Policies are defined against the client's original effort, so restore it
	// before matching mappings and applying the group's ceiling.
	originalEffort := strings.TrimSpace(gjson.GetBytes(anthropicBody, "output_config.effort").String())
	if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(anthropicBody, "thinking.type").String()), "disabled") {
		originalEffort = "none"
	}
	if originalEffort != "" {
		candidate, err = sjson.SetBytes(candidate, "reasoning.effort", originalEffort)
		if err != nil {
			return body, false, err
		}
	}
	result, changed, err := ApplyOpenAIReasoningEffortPolicyWithAction(candidate, policy.maxEffort, policy.mappings, policy.overLimit)
	if err != nil || !changed {
		return body, false, err
	}
	if requestModel != upstreamModel {
		result, err = sjson.SetBytes(result, "model", upstreamModel)
	}
	// The converter retains sampling only for disabled thinking. A none mapping
	// that enables reasoning must use the converter's normal reasoning shape.
	if err == nil && gjson.GetBytes(body, "reasoning.effort").String() == "none" && gjson.GetBytes(result, "reasoning.effort").String() != "none" {
		for _, key := range []string{"temperature", "top_p"} {
			result, err = sjson.DeleteBytes(result, key)
			if err != nil {
				return body, false, err
			}
		}
	}
	return result, err == nil, err
}
