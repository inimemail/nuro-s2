package service

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"go.uber.org/zap"
)

var (
	claude52FallbackPricing         = &LiteLLMModelPricing{InputCostPerToken: 8e-6, OutputCostPerToken: 40e-6, CacheCreationInputTokenCost: 10e-6, CacheCreationInputTokenCostAbove1hr: 16e-6, CacheReadInputTokenCost: 0.2e-6, LiteLLMProvider: "anthropic", Mode: "chat", SupportsPromptCaching: true}
	claudeSonnet55FallbackPricing   = &LiteLLMModelPricing{InputCostPerToken: 2e-6, OutputCostPerToken: 10e-6, CacheCreationInputTokenCost: 2.5e-6, CacheCreationInputTokenCostAbove1hr: 4e-6, CacheReadInputTokenCost: 0.1e-6, LiteLLMProvider: "anthropic", Mode: "chat", SupportsPromptCaching: true}
	openAIGPTImage26FallbackPricing = &LiteLLMModelPricing{InputCostPerToken: 5e-6, CacheReadInputTokenCost: 1.25e-6, InputCostPerImageToken: 8e-6, CacheReadInputImageTokenCost: 2e-6, OutputCostPerImageToken: 30e-6, LiteLLMProvider: "openai", Mode: "image_generation", SupportsPromptCaching: true}
	openAIModelDatePattern          = regexp.MustCompile(`-\d{8}$`)
	openAIModelBasePattern          = regexp.MustCompile(`^(gpt-\d+(?:\.\d+)?)(?:-|$)`)
	openAIGPT54FallbackPricing      = &LiteLLMModelPricing{
		InputCostPerToken:               2.5e-06, // $2.5 per MTok
		OutputCostPerToken:              1.5e-05, // $15 per MTok
		CacheReadInputTokenCost:         2.5e-07, // $0.25 per MTok
		LongContextInputTokenThreshold:  272000,
		LongContextInputCostMultiplier:  2.0,
		LongContextOutputCostMultiplier: 1.5,
		LiteLLMProvider:                 "openai",
		Mode:                            "chat",
		SupportsPromptCaching:           true,
	}
	openAIGPT6AstraFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   10e-6,
		InputCostPerTokenPriority:           20e-6,
		OutputCostPerToken:                  50e-6,
		OutputCostPerTokenPriority:          100e-6,
		CacheCreationInputTokenCost:         12.5e-6,
		CacheCreationInputTokenCostPriority: 25e-6,
		CacheReadInputTokenCost:             1e-6,
		CacheReadInputTokenCostPriority:     2e-6,
		LongContextInputTokenThreshold:      openAIGPT54LongContextInputThreshold,
		LongContextInputCostMultiplier:      openAIGPT54LongContextInputMultiplier,
		LongContextOutputCostMultiplier:     openAIGPT54LongContextOutputMultiplier,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT61TerraFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   1e-6,
		InputCostPerTokenPriority:           2e-6,
		OutputCostPerToken:                  5e-6,
		OutputCostPerTokenPriority:          10e-6,
		CacheCreationInputTokenCost:         1.25e-6,
		CacheCreationInputTokenCostPriority: 2.5e-6,
		CacheReadInputTokenCost:             0.05e-6,
		CacheReadInputTokenCostPriority:     0.1e-6,
		LongContextInputTokenThreshold:      272_000,
		LongContextInputCostMultiplier:      2,
		LongContextOutputCostMultiplier:     1.5,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT61SolFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   2e-6,
		InputCostPerTokenPriority:           4e-6,
		OutputCostPerToken:                  1e-5,
		OutputCostPerTokenPriority:          2e-5,
		CacheCreationInputTokenCost:         2.5e-6,
		CacheCreationInputTokenCostPriority: 5e-6,
		CacheReadInputTokenCost:             1e-7,
		CacheReadInputTokenCostPriority:     2e-7,
		LongContextInputTokenThreshold:      272000,
		LongContextInputCostMultiplier:      2,
		LongContextOutputCostMultiplier:     1.5,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT62AstraFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   8e-6,
		InputCostPerTokenPriority:           16e-6,
		OutputCostPerToken:                  4e-5,
		OutputCostPerTokenPriority:          8e-5,
		CacheCreationInputTokenCost:         10e-6,
		CacheCreationInputTokenCostPriority: 20e-6,
		CacheReadInputTokenCost:             4e-7,
		CacheReadInputTokenCostPriority:     8e-7,
		LongContextInputTokenThreshold:      272000,
		LongContextInputCostMultiplier:      2,
		LongContextOutputCostMultiplier:     1.5,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT62SolFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   2e-6,
		InputCostPerTokenPriority:           4e-6,
		OutputCostPerToken:                  1e-5,
		OutputCostPerTokenPriority:          2e-5,
		CacheCreationInputTokenCost:         2.5e-6,
		CacheCreationInputTokenCostPriority: 5e-6,
		CacheReadInputTokenCost:             1e-7,
		CacheReadInputTokenCostPriority:     2e-7,
		LongContextInputTokenThreshold:      272000,
		LongContextInputCostMultiplier:      2,
		LongContextOutputCostMultiplier:     1.5,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT55FallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:               5e-06,
		InputCostPerTokenPriority:       1e-05,
		OutputCostPerToken:              3e-05,
		OutputCostPerTokenPriority:      6e-05,
		CacheReadInputTokenCost:         5e-07,
		CacheReadInputTokenCostPriority: 1e-06,
		LongContextInputTokenThreshold:  openAIGPT54LongContextInputThreshold,
		LongContextInputCostMultiplier:  openAIGPT54LongContextInputMultiplier,
		LongContextOutputCostMultiplier: openAIGPT54LongContextOutputMultiplier,
		SupportsServiceTier:             true,
		LiteLLMProvider:                 "openai",
		Mode:                            "chat",
		SupportsPromptCaching:           true,
	}
	openAIGPT55ProFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:               3e-05,
		OutputCostPerToken:              1.8e-04,
		CacheReadInputTokenCost:         3e-06,
		LongContextInputTokenThreshold:  openAIGPT54LongContextInputThreshold,
		LongContextInputCostMultiplier:  openAIGPT54LongContextInputMultiplier,
		LongContextOutputCostMultiplier: openAIGPT54LongContextOutputMultiplier,
		SupportsServiceTier:             true,
		LiteLLMProvider:                 "openai",
		Mode:                            "responses",
		SupportsPromptCaching:           true,
	}
	openAIGPT56SolFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   5e-06,
		InputCostPerTokenPriority:           1e-05,
		OutputCostPerToken:                  3e-05,
		OutputCostPerTokenPriority:          6e-05,
		CacheCreationInputTokenCost:         6.25e-06,
		CacheCreationInputTokenCostPriority: 1.25e-05,
		CacheReadInputTokenCost:             5e-07,
		CacheReadInputTokenCostPriority:     1e-06,
		LongContextInputTokenThreshold:      openAIGPT54LongContextInputThreshold,
		LongContextInputCostMultiplier:      openAIGPT54LongContextInputMultiplier,
		LongContextOutputCostMultiplier:     openAIGPT54LongContextOutputMultiplier,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT56TerraFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   2e-06,
		InputCostPerTokenPriority:           4e-06,
		OutputCostPerToken:                  1.2e-05,
		OutputCostPerTokenPriority:          2.4e-05,
		CacheCreationInputTokenCost:         2.5e-06,
		CacheCreationInputTokenCostPriority: 5e-06,
		CacheReadInputTokenCost:             2e-07,
		CacheReadInputTokenCostPriority:     4e-07,
		LongContextInputTokenThreshold:      openAIGPT54LongContextInputThreshold,
		LongContextInputCostMultiplier:      openAIGPT54LongContextInputMultiplier,
		LongContextOutputCostMultiplier:     openAIGPT54LongContextOutputMultiplier,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT56LunaFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:                   1e-06,
		InputCostPerTokenPriority:           2e-06,
		OutputCostPerToken:                  6e-06,
		OutputCostPerTokenPriority:          1.2e-05,
		CacheCreationInputTokenCost:         1.25e-06,
		CacheCreationInputTokenCostPriority: 2.5e-06,
		CacheReadInputTokenCost:             1e-07,
		CacheReadInputTokenCostPriority:     2e-07,
		LongContextInputTokenThreshold:      openAIGPT54LongContextInputThreshold,
		LongContextInputCostMultiplier:      openAIGPT54LongContextInputMultiplier,
		LongContextOutputCostMultiplier:     openAIGPT54LongContextOutputMultiplier,
		SupportsServiceTier:                 true,
		LiteLLMProvider:                     "openai",
		Mode:                                "chat",
		SupportsPromptCaching:               true,
	}
	openAIGPT54MiniFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:       7.5e-07,
		OutputCostPerToken:      4.5e-06,
		CacheReadInputTokenCost: 7.5e-08,
		LiteLLMProvider:         "openai",
		Mode:                    "chat",
		SupportsPromptCaching:   true,
	}
	openAIGPT54NanoFallbackPricing = &LiteLLMModelPricing{
		InputCostPerToken:       2e-07,
		OutputCostPerToken:      1.25e-06,
		CacheReadInputTokenCost: 2e-08,
		LiteLLMProvider:         "openai",
		Mode:                    "chat",
		SupportsPromptCaching:   true,
	}
)

// LiteLLMModelPricing LiteLLM价格数据结构
// 只保留我们需要的字段，使用指针来处理可能缺失的值
type LiteLLMModelPricing struct {
	vertexPriceOverrides                map[string]bool
	CacheStorageCostPerTokenPerHour     float64 `json:"cache_storage_cost_per_token_per_hour"`
	PricingOverrideCacheStorage         bool    `json:"-"`
	InputCostPerToken                   float64 `json:"input_cost_per_token"`
	InputCostPerTokenPriority           float64 `json:"input_cost_per_token_priority"`
	OutputCostPerToken                  float64 `json:"output_cost_per_token"`
	OutputCostPerTokenPriority          float64 `json:"output_cost_per_token_priority"`
	CacheCreationInputTokenCost         float64 `json:"cache_creation_input_token_cost"`
	CacheCreationInputTokenCostPriority float64 `json:"cache_creation_input_token_cost_priority"`
	CacheCreationInputTokenCostAbove1hr float64 `json:"cache_creation_input_token_cost_above_1hr"`
	CacheReadInputTokenCost             float64 `json:"cache_read_input_token_cost"`
	CacheReadInputImageTokenCost        float64 `json:"cache_read_input_image_token_cost"`
	ImageCacheReadPriceExplicit         bool    `json:"-"`
	CacheReadInputTokenCostPriority     float64 `json:"cache_read_input_token_cost_priority"`
	LongContextInputTokenThreshold      int     `json:"long_context_input_token_threshold,omitempty"`
	LongContextInputCostMultiplier      float64 `json:"long_context_input_cost_multiplier,omitempty"`
	LongContextOutputCostMultiplier     float64 `json:"long_context_output_cost_multiplier,omitempty"`
	SupportsServiceTier                 bool    `json:"supports_service_tier"`
	LiteLLMProvider                     string  `json:"litellm_provider"`
	Mode                                string  `json:"mode"`
	SupportsPromptCaching               bool    `json:"supports_prompt_caching"`
	OutputCostPerImage                  float64 `json:"output_cost_per_image"`       // 图片生成模型每张图片价格
	OutputCostPerImageToken             float64 `json:"output_cost_per_image_token"` // 图片输出 token 价格
	InputCostPerImageToken              float64 `json:"input_cost_per_image_token"`  // 图片输入 token 价格
	TokenPricingAbsent                  bool    `json:"-"`
	PricingOverride                     bool    `json:"-"`
	PricingOverrideInput                bool    `json:"-"`
	PricingOverrideOutput               bool    `json:"-"`
	PricingOverrideCacheRead            bool    `json:"-"`
}

// PricingRemoteClient 远程价格数据获取接口
type PricingRemoteClient interface {
	FetchPricingJSON(ctx context.Context, url string) ([]byte, error)
	FetchHashText(ctx context.Context, url string) (string, error)
}

// LiteLLMRawEntry 用于解析原始JSON数据
type LiteLLMRawEntry struct {
	CacheStorageCostPerTokenPerHour     *float64 `json:"cache_storage_cost_per_token_per_hour"`
	InputCostPerToken                   *float64 `json:"input_cost_per_token"`
	InputCostPerTokenPriority           *float64 `json:"input_cost_per_token_priority"`
	OutputCostPerToken                  *float64 `json:"output_cost_per_token"`
	OutputCostPerTokenPriority          *float64 `json:"output_cost_per_token_priority"`
	CacheCreationInputTokenCost         *float64 `json:"cache_creation_input_token_cost"`
	CacheCreationInputTokenCostPriority *float64 `json:"cache_creation_input_token_cost_priority"`
	CacheCreationInputTokenCostAbove1hr *float64 `json:"cache_creation_input_token_cost_above_1hr"`
	CacheReadInputTokenCost             *float64 `json:"cache_read_input_token_cost"`
	CacheReadInputImageTokenCost        *float64 `json:"cache_read_input_image_token_cost"`
	CacheReadInputTokenCostPriority     *float64 `json:"cache_read_input_token_cost_priority"`
	LongContextInputTokenThreshold      *int     `json:"long_context_input_token_threshold"`
	LongContextInputCostMultiplier      *float64 `json:"long_context_input_cost_multiplier"`
	LongContextOutputCostMultiplier     *float64 `json:"long_context_output_cost_multiplier"`
	SupportsServiceTier                 bool     `json:"supports_service_tier"`
	LiteLLMProvider                     string   `json:"litellm_provider"`
	Mode                                string   `json:"mode"`
	SupportsPromptCaching               bool     `json:"supports_prompt_caching"`
	OutputCostPerImage                  *float64 `json:"output_cost_per_image"`
	OutputCostPerImageToken             *float64 `json:"output_cost_per_image_token"`
	InputCostPerImageToken              *float64 `json:"input_cost_per_image_token"`
}

// PricingService 动态价格服务
type PricingService struct {
	cfg          *config.Config
	remoteClient PricingRemoteClient
	// updateMu serializes background writers; readers never wait on disk/network.
	updateMu           sync.Mutex
	pendingPricingBody []byte // guarded by updateMu; retry on the existing sync tick
	mu                 sync.RWMutex
	pricingData        map[string]*LiteLLMModelPricing
	lastUpdated        time.Time
	localHash          string
	customFilesHash    string

	// lifecycleMu also serializes worker registration with Stop's Wait.
	lifecycleMu   sync.Mutex
	ctx           context.Context
	cancel        context.CancelFunc
	stopped       bool
	workerStarted bool
	wg            sync.WaitGroup
}

// NewPricingService 创建价格服务
func NewPricingService(cfg *config.Config, remoteClient PricingRemoteClient) *PricingService {
	s := &PricingService{
		cfg:          cfg,
		remoteClient: remoteClient,
		pricingData:  make(map[string]*LiteLLMModelPricing),
	}
	return s
}

// Initialize 初始化价格服务
func (s *PricingService) Initialize() error {
	if err := s.serviceContext().Err(); err != nil {
		return err
	}
	// 确保数据目录存在
	if err := os.MkdirAll(s.cfg.Pricing.DataDir, 0755); err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Failed to create data directory: %v", err)
	}

	// 首次加载价格数据
	if err := s.checkAndUpdatePricing(); err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Initial load failed, using fallback: %v", err)
		if err := s.useFallbackPricing(); err != nil {
			return fmt.Errorf("failed to load pricing data: %w", err)
		}
	}

	// 启动定时更新
	s.startUpdateScheduler()

	s.mu.RLock()
	count := len(s.pricingData)
	s.mu.RUnlock()
	logger.LegacyPrintf("service.pricing", "[Pricing] Service initialized with %d models", count)
	return nil
}

// Stop 停止价格服务
func (s *PricingService) Stop() {
	s.lifecycleMu.Lock()
	s.lifecycleContextLocked()
	s.stopped = true
	s.cancel()
	s.lifecycleMu.Unlock()
	s.wg.Wait()
}

// lifecycleContextLocked supports test services constructed without the constructor.
func (s *PricingService) lifecycleContextLocked() context.Context {
	if s.ctx == nil {
		s.ctx, s.cancel = context.WithCancel(context.Background())
	}
	return s.ctx
}

func (s *PricingService) serviceContext() context.Context {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.lifecycleContextLocked()
}

// startUpdateScheduler 启动定时更新调度器
func (s *PricingService) startUpdateScheduler() {
	if s == nil || s.cfg == nil {
		return
	}
	remoteEnabled := strings.TrimSpace(s.cfg.Pricing.RemoteURL) != ""
	customEnabled := strings.TrimSpace(s.cfg.Pricing.FallbackFile) != "" || strings.TrimSpace(s.cfg.Pricing.OverrideFile) != ""
	if !remoteEnabled && !customEnabled {
		logger.LegacyPrintf("service.pricing", "%s", "[Pricing] Remote sync disabled: pricing remote URL is empty")
		return
	}
	// 定期检查哈希更新
	hashInterval := time.Duration(s.cfg.Pricing.HashCheckIntervalMinutes) * time.Minute
	if hashInterval < time.Minute {
		hashInterval = 10 * time.Minute
	}

	s.lifecycleMu.Lock()
	if s.stopped || s.workerStarted {
		s.lifecycleMu.Unlock()
		return
	}
	ctx := s.lifecycleContextLocked()
	s.workerStarted = true
	s.wg.Add(1)
	s.lifecycleMu.Unlock()
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(hashInterval)
		defer ticker.Stop()

		// Local/fallback data is already available; remote startup work uses this
		// same bounded worker rather than blocking initialization.
		if remoteEnabled && ctx.Err() == nil {
			if err := s.syncWithRemote(); err != nil && ctx.Err() == nil {
				logger.LegacyPrintf("service.pricing", "[Pricing] Startup sync failed: %v", err)
			}
		}
		for {
			select {
			case <-ticker.C:
				if ctx.Err() != nil {
					return
				}
				if remoteEnabled {
					if err := s.syncWithRemote(); err != nil {
						logger.LegacyPrintf("service.pricing", "[Pricing] Sync failed: %v", err)
					}
				}
				if customEnabled {
					s.reloadIfCustomFilesChanged()
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	logger.LegacyPrintf("service.pricing", "[Pricing] Update scheduler started (check every %v, remote sync=%t, custom file watch=%t)", hashInterval, remoteEnabled, customEnabled)
}

func (s *PricingService) customPricingFilesFingerprint() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	paths := []string{s.cfg.Pricing.FallbackFile, s.cfg.Pricing.OverrideFile}
	if strings.TrimSpace(paths[0]) == "" && strings.TrimSpace(paths[1]) == "" {
		return ""
	}
	h := sha256.New()
	for _, raw := range paths {
		body, _ := os.ReadFile(strings.TrimSpace(raw))
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(body)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(body)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *PricingService) validateCustomPricingFiles() error {
	if s == nil || s.cfg == nil {
		return nil
	}
	for _, raw := range []string{s.cfg.Pricing.FallbackFile, s.cfg.Pricing.OverrideFile} {
		path := strings.TrimSpace(raw)
		if path == "" {
			continue
		}
		body, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		var object map[string]json.RawMessage
		if err := json.Unmarshal(body, &object); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if object == nil {
			return fmt.Errorf("%s: pricing file must contain a JSON object", path)
		}
		for name, entry := range object {
			if path == strings.TrimSpace(s.cfg.Pricing.OverrideFile) {
				err = validatePricingOverrideEntry(entry)
			} else if name != "sample_spec" {
				err = validatePricingFallbackEntry(entry)
			}
			if err != nil {
				return fmt.Errorf("%s: model %q: %w", path, name, err)
			}
		}
	}
	return nil
}

// Validate only fields consumed by pricing; catalog metadata may contain nested costs.
func validatePricingFallbackEntry(raw json.RawMessage) error {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return fmt.Errorf("entry must be a JSON object")
	}
	var entry LiteLLMRawEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return err
	}
	prices := map[string]*float64{
		"cache_storage_cost_per_token_per_hour":     entry.CacheStorageCostPerTokenPerHour,
		"input_cost_per_token":                      entry.InputCostPerToken,
		"input_cost_per_token_priority":             entry.InputCostPerTokenPriority,
		"output_cost_per_token":                     entry.OutputCostPerToken,
		"output_cost_per_token_priority":            entry.OutputCostPerTokenPriority,
		"cache_creation_input_token_cost":           entry.CacheCreationInputTokenCost,
		"cache_creation_input_token_cost_priority":  entry.CacheCreationInputTokenCostPriority,
		"cache_creation_input_token_cost_above_1hr": entry.CacheCreationInputTokenCostAbove1hr,
		"cache_read_input_token_cost":               entry.CacheReadInputTokenCost,
		"cache_read_input_image_token_cost":         entry.CacheReadInputImageTokenCost,
		"cache_read_input_token_cost_priority":      entry.CacheReadInputTokenCostPriority,
		"long_context_input_cost_multiplier":        entry.LongContextInputCostMultiplier,
		"long_context_output_cost_multiplier":       entry.LongContextOutputCostMultiplier,
		"output_cost_per_image":                     entry.OutputCostPerImage,
		"output_cost_per_image_token":               entry.OutputCostPerImageToken,
		"input_cost_per_image_token":                entry.InputCostPerImageToken,
	}
	for name, price := range prices {
		if price != nil && *price < 0 {
			return fmt.Errorf("field %s must be a non-negative number", name)
		}
	}
	if entry.LongContextInputTokenThreshold != nil && *entry.LongContextInputTokenThreshold < 0 {
		return fmt.Errorf("field long_context_input_token_threshold must be a non-negative integer")
	}
	return nil
}

func (s *PricingService) reloadIfCustomFilesChanged() {
	fingerprint := s.customPricingFilesFingerprint()
	s.mu.RLock()
	unchanged := fingerprint == s.customFilesHash
	s.mu.RUnlock()
	if unchanged {
		return
	}
	if err := s.validateCustomPricingFiles(); err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Custom pricing file changed but previous data kept: %v", err)
		return
	}
	if err := s.loadPricingData(s.getPricingFilePath()); err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Custom pricing file reload failed: %v", err)
		return
	}
	logger.LegacyPrintf("service.pricing", "[Pricing] Custom pricing files reloaded")
}

// checkAndUpdatePricing 检查并更新价格数据
func (s *PricingService) checkAndUpdatePricing() error {
	pricingFile := s.getPricingFilePath()

	// 检查本地文件是否存在
	if _, err := os.Stat(pricingFile); os.IsNotExist(err) {
		logger.LegacyPrintf("service.pricing", "%s", "[Pricing] Local pricing file not found, downloading...")
		return s.downloadPricingData()
	}

	// 先加载本地文件（确保服务可用），再检查是否需要更新
	if err := s.loadPricingData(pricingFile); err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Failed to load local file, downloading: %v", err)
		return s.downloadPricingData()
	}

	return nil
}

// syncWithRemote 与远程同步（基于哈希校验）
func (s *PricingService) syncWithRemote() error {
	if err := s.serviceContext().Err(); err != nil {
		return err
	}
	// Persistence failure must be retried even when the in-memory hash is current.
	s.updateMu.Lock()
	err := s.retryPricingPersistenceLocked()
	s.updateMu.Unlock()
	if err != nil {
		return err
	}
	// 如果配置了哈希URL，从远程获取哈希进行比对
	if s.cfg.Pricing.HashURL != "" {
		remoteHash, err := s.fetchRemoteHash()
		if err != nil {
			logger.LegacyPrintf("service.pricing", "[Pricing] Failed to fetch remote hash: %v", err)
			return nil // 哈希获取失败不影响正常使用
		}

		s.mu.RLock()
		localHash := s.localHash
		s.mu.RUnlock()

		if localHash == "" || remoteHash != localHash {
			logger.LegacyPrintf("service.pricing", "[Pricing] Remote hash differs (local=%s remote=%s), downloading new version...",
				localHash[:min(8, len(localHash))], remoteHash[:min(8, len(remoteHash))])
			return s.downloadPricingData()
		}
		logger.LegacyPrintf("service.pricing", "%s", "[Pricing] Hash check passed, no update needed")
		return nil
	}

	// 没有哈希URL时，基于时间检查
	pricingFile := s.getPricingFilePath()
	info, err := os.Stat(pricingFile)
	if err != nil {
		return s.downloadPricingData()
	}

	fileAge := time.Since(info.ModTime())
	maxAge := time.Duration(s.cfg.Pricing.UpdateIntervalHours) * time.Hour

	if fileAge > maxAge {
		logger.LegacyPrintf("service.pricing", "[Pricing] File is %v old, downloading...", fileAge.Round(time.Hour))
		return s.downloadPricingData()
	}

	return nil
}

// downloadPricingData 从远程下载价格数据
func (s *PricingService) downloadPricingData() error {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	if err := s.serviceContext().Err(); err != nil {
		return err
	}
	remoteURL, err := s.validatePricingURL(s.cfg.Pricing.RemoteURL)
	if err != nil {
		return err
	}
	logger.LegacyPrintf("service.pricing", "[Pricing] Downloading from %s", remoteURL)

	ctx, cancel := context.WithTimeout(s.serviceContext(), 30*time.Second)
	defer cancel()

	// 获取远程哈希（用于同步锚点，不作为完整性校验）
	var remoteHash string
	if strings.TrimSpace(s.cfg.Pricing.HashURL) != "" {
		remoteHash, err = s.fetchRemoteHash()
		if err != nil {
			logger.LegacyPrintf("service.pricing", "[Pricing] Failed to fetch remote hash (continuing): %v", err)
		}
	}

	body, err := s.remoteClient.FetchPricingJSON(ctx, remoteURL)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	// 哈希校验：不匹配时仅告警，不阻止更新
	// 远程哈希文件可能与数据文件不同步（如维护者更新了数据但未更新哈希文件）
	dataHash := sha256.Sum256(body)
	dataHashStr := hex.EncodeToString(dataHash[:])
	if remoteHash != "" && !strings.EqualFold(remoteHash, dataHashStr) {
		logger.LegacyPrintf("service.pricing", "[Pricing] Hash mismatch warning: remote=%s data=%s (hash file may be out of sync)",
			remoteHash[:min(8, len(remoteHash))], dataHashStr[:8])
	}

	fingerprint := s.customPricingFilesFingerprint()
	if err := s.validateCustomPricingFiles(); err != nil {
		return err
	}
	// 解析JSON数据（使用灵活的解析方式）
	data, err := s.parsePricingData(body)
	if err != nil {
		return fmt.Errorf("parse pricing data: %w", err)
	}
	data = s.mergeFallbackPricingData(data)
	data = s.mergeOverrideOnlyModels(data)

	// A changing overlay invalidates the whole candidate; retry at the existing tick.
	if fingerprint != s.customPricingFilesFingerprint() {
		return fmt.Errorf("custom pricing changed during update")
	}
	// Stop and candidate publication have a single order. A cancelled fetch can
	// never publish even when a client ignores cancellation and returns success.
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.pendingPricingBody = append([]byte(nil), body...)
	if err := s.retryPricingPersistenceLocked(); err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Persistence pending retry: %v", err)
	}

	// 更新内存数据
	s.mu.Lock()
	s.pricingData = data
	s.lastUpdated = time.Now()
	s.localHash = dataHashStr
	s.customFilesHash = fingerprint
	s.mu.Unlock()

	logger.LegacyPrintf("service.pricing", "[Pricing] Downloaded %d models successfully", len(data))
	return nil
}

// parsePricingData 解析价格数据（处理各种格式）
func (s *PricingService) parsePricingData(body []byte) (map[string]*LiteLLMModelPricing, error) {
	// 首先解析为 map[string]json.RawMessage
	var rawData map[string]json.RawMessage
	if err := json.Unmarshal(body, &rawData); err != nil {
		return nil, fmt.Errorf("parse raw JSON: %w", err)
	}
	overrides := s.loadPricingOverrideEntries()
	rawData = applyPricingOverrides(rawData, overrides)

	result := make(map[string]*LiteLLMModelPricing)
	skipped := 0

	for modelName, rawEntry := range rawData {
		// 跳过 sample_spec 等文档条目
		if modelName == "sample_spec" {
			continue
		}

		// 尝试解析每个条目
		var entry LiteLLMRawEntry
		if err := json.Unmarshal(rawEntry, &entry); err != nil {
			skipped++
			continue
		}

		// 只保留有有效价格的条目
		if entry.InputCostPerToken == nil && entry.OutputCostPerToken == nil && entry.OutputCostPerImage == nil && entry.OutputCostPerImageToken == nil && entry.InputCostPerImageToken == nil {
			continue
		}

		overrideFields := pricingOverrideFields(overrides[modelName])
		var overrideObject map[string]json.RawMessage
		_ = json.Unmarshal(overrides[modelName], &overrideObject)
		_, storageOverride := overrideObject["cache_storage_cost_per_token_per_hour"]
		if string(overrideObject["cache_storage_cost_per_token_per_hour"]) == "null" {
			storageOverride = false
		}
		regionalOverrides := make(map[string]bool)
		for _, field := range []string{"input_cost_per_token_priority", "output_cost_per_token_priority", "cache_read_input_token_cost_priority", "cache_creation_input_token_cost", "cache_creation_input_token_cost_priority", "cache_creation_input_token_cost_above_1hr", "input_cost_per_image_token", "output_cost_per_image_token", "cache_read_input_image_token_cost", "output_cost_per_image"} {
			raw, present := overrideObject[field]
			regionalOverrides[field] = present && string(raw) != "null"
		}
		pricing := &LiteLLMModelPricing{
			vertexPriceOverrides:        regionalOverrides,
			LiteLLMProvider:             entry.LiteLLMProvider,
			PricingOverrideCacheStorage: storageOverride,
			Mode:                        entry.Mode,
			SupportsPromptCaching:       entry.SupportsPromptCaching,
			SupportsServiceTier:         entry.SupportsServiceTier,
			TokenPricingAbsent:          entry.InputCostPerToken == nil && entry.OutputCostPerToken == nil,
			PricingOverride:             overrideFields.input || overrideFields.output || overrideFields.cacheRead,
			PricingOverrideInput:        overrideFields.input,
			PricingOverrideOutput:       overrideFields.output,
			PricingOverrideCacheRead:    overrideFields.cacheRead,
		}

		if entry.CacheStorageCostPerTokenPerHour != nil {
			pricing.CacheStorageCostPerTokenPerHour = *entry.CacheStorageCostPerTokenPerHour
		}
		if entry.InputCostPerToken != nil {
			pricing.InputCostPerToken = *entry.InputCostPerToken
		}
		if entry.InputCostPerTokenPriority != nil {
			pricing.InputCostPerTokenPriority = *entry.InputCostPerTokenPriority
		}
		if entry.OutputCostPerToken != nil {
			pricing.OutputCostPerToken = *entry.OutputCostPerToken
		}
		if entry.OutputCostPerTokenPriority != nil {
			pricing.OutputCostPerTokenPriority = *entry.OutputCostPerTokenPriority
		}
		if entry.CacheCreationInputTokenCost != nil {
			pricing.CacheCreationInputTokenCost = *entry.CacheCreationInputTokenCost
		}
		if entry.CacheCreationInputTokenCostPriority != nil {
			pricing.CacheCreationInputTokenCostPriority = *entry.CacheCreationInputTokenCostPriority
		}
		if entry.CacheCreationInputTokenCostAbove1hr != nil {
			pricing.CacheCreationInputTokenCostAbove1hr = *entry.CacheCreationInputTokenCostAbove1hr
		}
		if entry.CacheReadInputTokenCost != nil {
			pricing.CacheReadInputTokenCost = *entry.CacheReadInputTokenCost
		}
		if entry.CacheReadInputImageTokenCost != nil {
			pricing.CacheReadInputImageTokenCost = *entry.CacheReadInputImageTokenCost
			pricing.ImageCacheReadPriceExplicit = true
		}
		if entry.CacheReadInputTokenCostPriority != nil {
			pricing.CacheReadInputTokenCostPriority = *entry.CacheReadInputTokenCostPriority
		}
		if entry.LongContextInputTokenThreshold != nil {
			pricing.LongContextInputTokenThreshold = *entry.LongContextInputTokenThreshold
		}
		if entry.LongContextInputCostMultiplier != nil {
			pricing.LongContextInputCostMultiplier = *entry.LongContextInputCostMultiplier
		}
		if entry.LongContextOutputCostMultiplier != nil {
			pricing.LongContextOutputCostMultiplier = *entry.LongContextOutputCostMultiplier
		}
		if entry.OutputCostPerImage != nil {
			pricing.OutputCostPerImage = *entry.OutputCostPerImage
		}
		if entry.OutputCostPerImageToken != nil {
			pricing.OutputCostPerImageToken = *entry.OutputCostPerImageToken
		}
		if entry.InputCostPerImageToken != nil {
			pricing.InputCostPerImageToken = *entry.InputCostPerImageToken
		}

		result[modelName] = pricing
	}

	if skipped > 0 {
		logger.LegacyPrintf("service.pricing", "[Pricing] Skipped %d invalid entries", skipped)
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("no valid pricing entries found")
	}

	return result, nil
}

type pricingOverrideFieldSet struct {
	input     bool
	output    bool
	cacheRead bool
}

func pricingOverrideFields(entry json.RawMessage) pricingOverrideFieldSet {
	var fields map[string]json.RawMessage
	if len(entry) == 0 || json.Unmarshal(entry, &fields) != nil {
		return pricingOverrideFieldSet{}
	}
	isSet := func(name string) bool {
		value, ok := fields[name]
		return ok && string(value) != "null"
	}
	return pricingOverrideFieldSet{
		input:     isSet("input_cost_per_token"),
		output:    isSet("output_cost_per_token"),
		cacheRead: isSet("cache_read_input_token_cost"),
	}
}

// applyPricingOverrides shallow-merges configured model patches into existing entries.
// Invalid override files are ignored as a whole so the last valid catalog remains usable.
func applyPricingOverrides(rawData map[string]json.RawMessage, overrides map[string]json.RawMessage) map[string]json.RawMessage {
	for name, patch := range overrides {
		base, ok := rawData[name]
		if !ok {
			continue
		}
		merged, ok := mergePricingOverrideEntry(base, patch)
		if ok {
			rawData[name] = merged
		}
	}
	return rawData
}

func (s *PricingService) loadPricingOverrideEntries() map[string]json.RawMessage {
	if s == nil || s.cfg == nil {
		return nil
	}
	path := strings.TrimSpace(s.cfg.Pricing.OverrideFile)
	if path == "" {
		return nil
	}
	body, err := os.ReadFile(path)
	if err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Warning: override merge skipped: %v", err)
		return nil
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(body, &entries); err != nil || entries == nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Warning: override merge skipped: invalid JSON object")
		return nil
	}
	for name, entry := range entries {
		if err := validatePricingOverrideEntry(entry); err != nil {
			logger.LegacyPrintf("service.pricing", "[Pricing] Warning: override merge skipped: model %q: %v", name, err)
			return nil
		}
	}
	return entries
}

func validatePricingOverrideEntry(entry json.RawMessage) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(entry, &fields); err != nil || fields == nil {
		return fmt.Errorf("entry must be a JSON object")
	}
	stringFields := map[string]bool{"litellm_provider": true, "mode": true}
	boolFields := map[string]bool{"supports_service_tier": true, "supports_prompt_caching": true}
	intFields := map[string]bool{"long_context_input_token_threshold": true}
	for name, raw := range fields {
		if string(raw) == "null" {
			continue
		}
		switch {
		case stringFields[name]:
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return fmt.Errorf("field %s must be a string", name)
			}
		case boolFields[name]:
			var value bool
			if err := json.Unmarshal(raw, &value); err != nil {
				return fmt.Errorf("field %s must be a boolean", name)
			}
		case intFields[name]:
			var value int
			if err := json.Unmarshal(raw, &value); err != nil || value < 0 {
				return fmt.Errorf("field %s must be a non-negative integer", name)
			}
		case strings.Contains(name, "cost") || strings.Contains(name, "price") || strings.Contains(name, "multiplier"):
			var value float64
			if err := json.Unmarshal(raw, &value); err != nil || value < 0 {
				return fmt.Errorf("field %s must be a non-negative number", name)
			}
		}
	}
	return nil
}

func mergePricingOverrideEntry(base, patch json.RawMessage) (json.RawMessage, bool) {
	var patchFields map[string]json.RawMessage
	if err := json.Unmarshal(patch, &patchFields); err != nil || patchFields == nil {
		return nil, false
	}
	merged := make(map[string]json.RawMessage, len(patchFields))
	if err := json.Unmarshal(base, &merged); err != nil || merged == nil {
		merged = make(map[string]json.RawMessage, len(patchFields))
	}
	for name, value := range patchFields {
		if string(value) == "null" {
			delete(merged, name)
			continue
		}
		merged[name] = value
	}
	out, err := json.Marshal(merged)
	return out, err == nil
}

func (s *PricingService) mergeOverrideOnlyModels(data map[string]*LiteLLMModelPricing) map[string]*LiteLLMModelPricing {
	overrides := s.loadPricingOverrideEntries()
	if len(overrides) == 0 {
		return data
	}
	if data == nil {
		data = make(map[string]*LiteLLMModelPricing)
	}
	leftover := make(map[string]json.RawMessage)
	for name, patch := range overrides {
		if _, exists := data[name]; !exists {
			leftover[name] = patch
		}
	}
	if len(leftover) == 0 {
		return data
	}
	body, err := json.Marshal(leftover)
	if err == nil {
		if parsed, parseErr := s.parsePricingData(body); parseErr == nil {
			for name, pricing := range parsed {
				data[name] = pricing
			}
		}
	}
	missing := make([]string, 0)
	for name := range leftover {
		if _, exists := data[name]; !exists {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		logger.LegacyPrintf("service.pricing", "[Pricing] Warning: override had no effect for %d model(s): %s", len(missing), strings.Join(missing, ", "))
	}
	return data
}

// loadPricingData 从本地文件加载价格数据
func (s *PricingService) loadPricingData(filePath string) error {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	return s.loadPricingDataLocked(filePath)
}

// Caller holds updateMu, including the startup fallback copy path.
func (s *PricingService) loadPricingDataLocked(filePath string) error {
	if err := s.serviceContext().Err(); err != nil {
		return err
	}
	// Do not replace a newer in-memory update with an older disk file after a failed save.
	if err := s.retryPricingPersistenceLocked(); err != nil {
		return err
	}
	fingerprint := s.customPricingFilesFingerprint()
	if err := s.validateCustomPricingFiles(); err != nil {
		return err
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read file failed: %w", err)
	}

	// 使用灵活的解析方式
	pricingData, err := s.parsePricingData(data)
	if err != nil {
		return fmt.Errorf("parse pricing data: %w", err)
	}
	pricingData = s.mergeFallbackPricingData(pricingData)
	pricingData = s.mergeOverrideOnlyModels(pricingData)

	// 计算哈希
	hash := sha256.Sum256(data)
	hashStr := hex.EncodeToString(hash[:])

	info, _ := os.Stat(filePath)
	updated := time.Now()
	if info != nil {
		updated = info.ModTime()
	}
	if fingerprint != s.customPricingFilesFingerprint() {
		return fmt.Errorf("custom pricing changed during load")
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.stopped {
		return context.Canceled
	}
	s.mu.Lock()
	s.pricingData = pricingData
	s.localHash = hashStr // actual body is authoritative; the sidecar is advisory
	s.customFilesHash = fingerprint
	s.lastUpdated = updated
	s.mu.Unlock()

	logger.LegacyPrintf("service.pricing", "[Pricing] Loaded %d models from %s", len(pricingData), filePath)
	return nil
}

func (s *PricingService) mergeFallbackPricingData(data map[string]*LiteLLMModelPricing) map[string]*LiteLLMModelPricing {
	if data == nil {
		data = make(map[string]*LiteLLMModelPricing)
	}
	if s == nil || s.cfg == nil || strings.TrimSpace(s.cfg.Pricing.FallbackFile) == "" {
		return data
	}
	fallbackBody, err := os.ReadFile(s.cfg.Pricing.FallbackFile)
	if err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Fallback merge skipped: %v", err)
		return data
	}
	fallbackData, err := s.parsePricingData(fallbackBody)
	if err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Fallback merge parse skipped: %v", err)
		return data
	}
	merged := 0
	for modelName, pricing := range fallbackData {
		if _, ok := data[modelName]; ok {
			continue
		}
		data[modelName] = pricing
		merged++
	}
	if merged > 0 {
		logger.LegacyPrintf("service.pricing", "[Pricing] Merged %d fallback-only models", merged)
	}
	return data
}

// useFallbackPricing 使用回退价格文件
func (s *PricingService) useFallbackPricing() error {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	if err := s.serviceContext().Err(); err != nil {
		return err
	}
	fallbackFile := s.cfg.Pricing.FallbackFile

	if _, err := os.Stat(fallbackFile); os.IsNotExist(err) {
		return fmt.Errorf("fallback file not found: %s", fallbackFile)
	}

	logger.LegacyPrintf("service.pricing", "[Pricing] Using fallback file: %s", fallbackFile)

	fingerprint := s.customPricingFilesFingerprint()
	if err := s.validateCustomPricingFiles(); err != nil {
		return err
	}
	// 复制到数据目录
	data, err := os.ReadFile(fallbackFile)
	if err != nil {
		return fmt.Errorf("read fallback failed: %w", err)
	}
	if fingerprint != s.customPricingFilesFingerprint() {
		return fmt.Errorf("custom pricing changed during fallback copy")
	}

	pricingFile := s.getPricingFilePath()
	if err := writeAtomicPricingFile(pricingFile, data); err != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] Failed to copy fallback: %v", err)
	}

	return s.loadPricingDataLocked(fallbackFile)
}

// fetchRemoteHash 从远程获取哈希值
func (s *PricingService) fetchRemoteHash() (string, error) {
	hashURL, err := s.validatePricingURL(s.cfg.Pricing.HashURL)
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(s.serviceContext(), 10*time.Second)
	defer cancel()

	hash, err := s.remoteClient.FetchHashText(ctx, hashURL)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(hash), nil
}

func (s *PricingService) validatePricingURL(raw string) (string, error) {
	if s.cfg != nil && !s.cfg.Security.URLAllowlist.Enabled {
		normalized, err := urlvalidator.ValidateURLFormat(raw, s.cfg.Security.URLAllowlist.AllowInsecureHTTP)
		if err != nil {
			return "", fmt.Errorf("invalid pricing url: %w", err)
		}
		return normalized, nil
	}
	normalized, err := urlvalidator.ValidateHTTPSURL(raw, urlvalidator.ValidationOptions{
		AllowedHosts:     s.cfg.Security.URLAllowlist.PricingHosts,
		RequireAllowlist: true,
		AllowPrivate:     s.cfg.Security.URLAllowlist.AllowPrivateHosts,
	})
	if err != nil {
		return "", fmt.Errorf("invalid pricing url: %w", err)
	}
	return normalized, nil
}

// GetModelPricing 获取模型价格（带模糊匹配）
func (s *PricingService) GetModelPricing(modelName string) *LiteLLMModelPricing {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if modelName == "" {
		return nil
	}

	// 标准化模型名称（同时兼容 "models/xxx"、VertexAI 资源名等前缀）
	modelLower := strings.ToLower(strings.TrimSpace(modelName))
	lookupCandidates := s.buildModelLookupCandidates(modelLower)

	// 1. 精确匹配
	for _, candidate := range lookupCandidates {
		if candidate == "" {
			continue
		}
		if pricing := s.sharedCatalogPrice(candidate); pricing != nil {
			return pricing
		}
	}

	if id := claude56PriceID(modelLower); id != "" {
		return s.claude56CatalogPrice(id)
	}
	// 2. 处理常见的模型名称变体
	// Preserve exact custom cards above, then resolve the Fast alias before
	// fuzzy matching can accidentally select a different Grok family price.
	if lastSegment(modelLower) == "grok-4.7-build-fast" {
		if pricing := s.sharedCatalogPrice("grok-4.7-fast"); pricing != nil {
			return pricing
		}
	}

	// claude-opus-4-5-20251101 -> claude-opus-4.5-20251101
	for _, candidate := range lookupCandidates {
		normalized := strings.ReplaceAll(candidate, "-4-5-", "-4.5-")
		if pricing := s.sharedCatalogPrice(normalized); pricing != nil {
			return pricing
		}
	}

	// 3. 尝试模糊匹配（去掉版本号后缀）
	// claude-opus-4-5-20251101 -> claude-opus-4.5
	baseName := s.extractBaseName(lookupCandidates[0])
	if baseName != "" {
		for key, pricing := range s.pricingData {
			if claude56PriceID(key) != "" {
				continue
			}
			keyBase := s.extractBaseName(strings.ToLower(key))
			if keyBase == baseName && !isOllamaCloudCatalogPrice(key, pricing) {
				return pricing
			}
		}
	}

	// 4. 基于模型系列匹配（Claude）
	if pricing := s.matchByModelFamily(lookupCandidates[0]); pricing != nil {
		return pricing
	}

	// 5. OpenAI 模型回退策略
	if strings.HasPrefix(lookupCandidates[0], "gpt-") {
		return s.matchOpenAIModel(lookupCandidates[0])
	}

	return nil
}

func isOllamaCloudCatalogPrice(key string, price *LiteLLMModelPricing) bool {
	return strings.HasPrefix(key, "ollama_cloud/") ||
		(price != nil && strings.EqualFold(price.LiteLLMProvider, PlatformOllamaCloud))
}

// The caller holds the catalog read lock.
func (s *PricingService) sharedCatalogPrice(key string) *LiteLLMModelPricing {
	price := s.pricingData[key]
	if isOllamaCloudCatalogPrice(key, price) {
		return nil
	}
	return price
}

func (s *PricingService) buildModelLookupCandidates(modelLower string) []string {
	rawCandidates := []string{
		modelLower,
		strings.TrimPrefix(modelLower, "models/"),
		lastSegment(modelLower),
		lastSegment(strings.TrimPrefix(modelLower, "models/")),
	}
	normalized := normalizeModelNameForPricing(modelLower)
	candidates := rawCandidates
	if isAntigravityThinkingTierAlias(lastSegment(modelLower)) {
		// Exact tier entries, when present, must win over the shared base price.
		candidates = append(candidates, normalized)
	} else {
		candidates = append([]string{normalized}, candidates...)
	}

	seen := make(map[string]struct{}, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	if len(out) == 0 {
		return []string{modelLower}
	}
	return out
}

func normalizeModelNameForPricing(model string) string {
	// Common Gemini/VertexAI forms:
	// - models/gemini-2.0-flash-exp
	// - publishers/google/models/gemini-2.5-pro
	// - projects/.../locations/.../publishers/google/models/gemini-2.5-pro
	model = strings.TrimSpace(model)
	model = strings.TrimLeft(model, "/")
	model = strings.TrimPrefix(model, "models/")
	model = strings.TrimPrefix(model, "publishers/google/models/")

	if idx := strings.LastIndex(model, "/publishers/google/models/"); idx != -1 {
		model = model[idx+len("/publishers/google/models/"):]
	}
	if idx := strings.LastIndex(model, "/models/"); idx != -1 {
		model = model[idx+len("/models/"):]
	}

	model = strings.TrimLeft(model, "/")
	if canonical := canonicalizeOpenAIModelAliasSpelling(model); canonical != "" {
		if canonical == "gpt-6" {
			return "gpt-6-astra"
		}
		if canonical == "gpt-5.6" {
			return "gpt-5.6-sol"
		}
		if suffix, ok := strings.CutPrefix(canonical, "gpt-5.6-"); ok && (suffix == "max" || isKnownCodexModelSuffix(suffix)) {
			return "gpt-5.6-sol"
		}
		return canonical
	}
	return normalizeAntigravityClaudeTierAlias(normalizeGeminiThinkingTierAlias(model))
}

// normalizeAntigravityClaudeTierAlias maps Antigravity's Claude 5.5 thinking-tier
// model IDs (claude-opus-5-5-high, claude-sonnet-5-5-low, ...) to the public base
// model. Like the Gemini tiers, the suffix selects reasoning depth rather than a
// separate token rate; without this the IDs fall into substring family matching
// and are billed as claude-opus-5 / claude-sonnet-4-5.
func normalizeAntigravityClaudeTierAlias(model string) string {
	for _, baseModel := range []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-opus-5-6", "claude-sonnet-5-6"} {
		for _, tier := range []string{"-high", "-low", "-medium"} {
			if model == baseModel+tier {
				return baseModel
			}
		}
	}
	return model
}

// isAntigravityThinkingTierAlias reports whether model is an Antigravity
// Gemini or Claude thinking-tier alias of a priced base model.
func isAntigravityThinkingTierAlias(model string) bool {
	return normalizeGeminiThinkingTierAlias(model) != model || normalizeAntigravityClaudeTierAlias(model) != model
}

// normalizeGeminiThinkingTierAlias maps Antigravity's Gemini thinking-tier
// model IDs to the public base model. The tier controls reasoning behavior, not
// the published token rate, so this keeps -high/-low/-medium and -tiered
// requests on the corresponding base model's price card.
func normalizeGeminiThinkingTierAlias(model string) string {
	for _, baseModel := range []string{"gemini-3.6-flash", "gemini-3.7-flash", "gemini-3.8-flash", "gemini-4-argon", "gemini-4-carbon", "gemini-4-hydrogen"} {
		for _, tier := range []string{"-high", "-low", "-medium", "-tiered"} {
			if model == baseModel+tier {
				return baseModel
			}
		}
	}
	return model
}

func lastSegment(model string) string {
	if idx := strings.LastIndex(model, "/"); idx != -1 {
		return model[idx+1:]
	}
	return model
}

// extractBaseName 提取基础模型名称（去掉日期版本号）
func (s *PricingService) extractBaseName(model string) string {
	// 移除日期后缀 (如 -20251101, -20241022)
	parts := strings.Split(model, "-")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		// 跳过看起来像日期的部分（8位数字）
		if len(part) == 8 && isNumeric(part) {
			continue
		}
		// 跳过版本号（如 v1:0）
		if strings.Contains(part, ":") {
			continue
		}
		result = append(result, part)
	}
	return strings.Join(result, "-")
}

func claude56PriceID(model string) string {
	if !strings.Contains(model, "5-6") && !strings.Contains(model, "5.6") {
		return ""
	}
	return claude.Claude56ModelID(normalizeAntigravityClaudeTierAlias(lastSegment(model)))
}

// A stale remote catalog must not substitute a customized 5.5 or Opus 5 price.
func (s *PricingService) claude56CatalogPrice(id string) *LiteLLMModelPricing {
	if p := s.sharedCatalogPrice(id); p != nil {
		return p
	}
	if id == "claude-sonnet-5-6" {
		p := *claudeSonnet55FallbackPricing
		return &p
	}
	return &LiteLLMModelPricing{InputCostPerToken: 4e-6, OutputCostPerToken: 20e-6, CacheReadInputTokenCost: .2e-6, CacheCreationInputTokenCost: 5e-6, CacheCreationInputTokenCostAbove1hr: 8e-6, InputCostPerTokenPriority: 8e-6, OutputCostPerTokenPriority: 40e-6, CacheReadInputTokenCostPriority: .4e-6, CacheCreationInputTokenCostPriority: 10e-6, LiteLLMProvider: "anthropic", Mode: "chat", SupportsPromptCaching: true}
}

// matchByModelFamily 基于模型系列匹配
func (s *PricingService) matchByModelFamily(model string) *LiteLLMModelPricing {
	if id := claude56PriceID(model); id != "" {
		return s.claude56CatalogPrice(id)
	}
	for _, entry := range []struct {
		matches bool
		name    string
		price   *LiteLLMModelPricing
	}{
		{claude.IsFable52(model), "claude-fable-5-2", claude52FallbackPricing},
		{claude.IsMythos52(model), "claude-mythos-5-2", claude52FallbackPricing},
		{claude.IsSonnet55(model), "claude-sonnet-5-5", claudeSonnet55FallbackPricing},
	} {
		if entry.matches {
			if p := s.sharedCatalogPrice(entry.name); p != nil {
				return p
			}
			return entry.price
		}
	}
	model = normalizeAntigravityClaudeTierAlias(model)
	if claude.IsHaiku55(model) {
		if pricing := s.sharedCatalogPrice("claude-haiku-5-5"); pricing != nil {
			return pricing
		}
		return &LiteLLMModelPricing{
			InputCostPerToken: 0.1e-6, OutputCostPerToken: 0.5e-6,
			CacheCreationInputTokenCost: 0.125e-6, CacheCreationInputTokenCostAbove1hr: 0.2e-6,
			CacheReadInputTokenCost: 0.01e-6, LongContextInputTokenThreshold: 100000,
			LongContextInputCostMultiplier: 5, LongContextOutputCostMultiplier: 5,
			LiteLLMProvider: "anthropic", Mode: "chat", SupportsPromptCaching: true,
		}
	}
	// modelFamily 定义一个模型系列的匹配和定价查找规则。
	type modelFamily struct {
		name    string   // 系列名称
		match   []string // 用于将模型归类到此系列的模式（strings.Contains 匹配）
		pricing []string // 用于在定价数据中查找价格的模式（nil 则复用 match；可包含低版本 fallback）
	}

	// 按特异性降序排列：高版本号在前，避免 "claude-opus-4"（opus-4 系列）
	// 因子串关系误匹配 "claude-opus-4-7"（opus-4.7 系列）。
	// 注意：原 map 实现存在 Go map 迭代随机性导致的同类 bug，此处改为有序切片修复。
	families := []modelFamily{
		{name: "opus-5.5", match: []string{"claude-opus-5-5", "claude-opus-5.5"}, pricing: []string{"claude-opus-5-5"}},
		{name: "opus-5", match: []string{"claude-opus-5"}, pricing: []string{"claude-opus-5", "claude-opus-4-8"}},
		{name: "opus-4.8", match: []string{"claude-opus-4-8", "claude-opus-4.8"}, pricing: []string{"claude-opus-4-8", "claude-opus-4.8", "claude-opus-4-7"}},
		{name: "opus-4.7", match: []string{"claude-opus-4-7", "claude-opus-4.7"}, pricing: []string{"claude-opus-4-7", "claude-opus-4.7", "claude-opus-4-6"}},
		{name: "opus-4.6", match: []string{"claude-opus-4-6", "claude-opus-4.6"}},
		{name: "opus-4.5", match: []string{"claude-opus-4-5", "claude-opus-4.5"}},
		{name: "opus-4", match: []string{"claude-opus-4", "claude-3-opus"}},
		{name: "sonnet-5.5", match: []string{"claude-sonnet-5-5", "claude-sonnet-5.5"}},
		{name: "sonnet-4.5", match: []string{"claude-sonnet-4-5", "claude-sonnet-4.5"}},
		{name: "sonnet-4", match: []string{"claude-sonnet-4", "claude-3-5-sonnet"}},
		{name: "sonnet-3.5", match: []string{"claude-3-5-sonnet", "claude-3.5-sonnet"}},
		{name: "sonnet-3", match: []string{"claude-3-sonnet"}},
		{name: "haiku-3.5", match: []string{"claude-3-5-haiku", "claude-3.5-haiku"}},
		{name: "haiku-3", match: []string{"claude-3-haiku"}},
	}

	// Phase 1: 按有序切片归类（最具体的系列优先匹配）
	var matched *modelFamily
	for i := range families {
		for _, pattern := range families[i].match {
			if strings.Contains(model, pattern) || strings.Contains(model, strings.ReplaceAll(pattern, "-", "")) {
				matched = &families[i]
				break
			}
		}
		if matched != nil {
			break
		}
	}

	// Phase 2: 二次兜底——当模型 ID 不含已知模式串时，按关键字粗分
	if matched == nil {
		var fallbackName string
		switch {
		case strings.Contains(model, "opus"):
			switch {
			case strings.Contains(model, "opus-5") || strings.Contains(model, "opus5"):
				fallbackName = "opus-5"
			case strings.Contains(model, "4.8") || strings.Contains(model, "4-8"):
				fallbackName = "opus-4.8"
			case strings.Contains(model, "4.7") || strings.Contains(model, "4-7"):
				fallbackName = "opus-4.7"
			case strings.Contains(model, "4.6") || strings.Contains(model, "4-6"):
				fallbackName = "opus-4.6"
			case strings.Contains(model, "4.5") || strings.Contains(model, "4-5"):
				fallbackName = "opus-4.5"
			default:
				fallbackName = "opus-4"
			}
		case strings.Contains(model, "sonnet"):
			switch {
			case strings.Contains(model, "5.5") || strings.Contains(model, "5-5"):
				fallbackName = "sonnet-5.5"
			case strings.Contains(model, "4.5") || strings.Contains(model, "4-5"):
				fallbackName = "sonnet-4.5"
			case strings.Contains(model, "3-5") || strings.Contains(model, "3.5"):
				fallbackName = "sonnet-3.5"
			default:
				fallbackName = "sonnet-4"
			}
		case strings.Contains(model, "haiku"):
			switch {
			case strings.Contains(model, "3-5") || strings.Contains(model, "3.5"):
				fallbackName = "haiku-3.5"
			default:
				fallbackName = "haiku-3"
			}
		}
		if fallbackName != "" {
			for i := range families {
				if families[i].name == fallbackName {
					matched = &families[i]
					break
				}
			}
		}
	}

	if matched == nil {
		return nil
	}

	// Phase 3: 在定价数据中查找该系列的价格
	lookups := matched.pricing
	if lookups == nil {
		lookups = matched.match
	}
	for _, pattern := range lookups {
		for key, pricing := range s.pricingData {
			keyLower := strings.ToLower(key)
			if claude56PriceID(keyLower) != "" {
				continue
			}
			if strings.Contains(keyLower, pattern) && !isOllamaCloudCatalogPrice(keyLower, pricing) {
				logger.LegacyPrintf("service.pricing", "[Pricing] Fuzzy matched %s -> %s", model, key)
				return pricing
			}
		}
	}

	return nil
}

// matchOpenAIModel OpenAI 模型回退匹配策略
// 回退顺序：
// 1. gpt-5.3-codex-spark* -> gpt-5.1-codex（按业务要求固定计费）
// 2. gpt-5.2-codex -> gpt-5.2（去掉后缀如 -codex, -mini, -max 等）
// 3. gpt-5.2-20251222 -> gpt-5.2（去掉日期版本号）
// 4. gpt-5.3-codex -> gpt-5.2-codex
// 5. gpt-5.4* -> 业务静态兜底价
// 6. 最终回退到 DefaultTestModel (gpt-5.1-codex)
func (s *PricingService) matchOpenAIModel(model string) *LiteLLMModelPricing {
	if openai.GPT63ModelID(model) != "" {
		if pricing := s.sharedCatalogPrice("gpt-6.3-astra"); pricing != nil {
			return pricing
		}
		return openAIGPT62AstraFallbackPricing
	}
	if id := openai.GPT62ModelID(model); id != "" {
		if p := s.sharedCatalogPrice(id); p != nil {
			return p
		}
		if id == "gpt-6.2-sol" {
			return openAIGPT62SolFallbackPricing
		}
		return openAIGPT62AstraFallbackPricing
	}
	if strings.HasPrefix(model, "gpt-5.3-codex-spark") {
		if pricing := s.sharedCatalogPrice("gpt-5.1-codex"); pricing != nil {
			logger.LegacyPrintf("service.pricing", "[Pricing][SparkBilling] %s -> %s billing", model, "gpt-5.1-codex")
			logger.With(zap.String("component", "service.pricing")).
				Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.1-codex"))
			return pricing
		}
	}

	// 尝试的回退变体
	variants := s.generateOpenAIModelVariants(model, openAIModelDatePattern)

	for _, variant := range variants {
		if pricing := s.sharedCatalogPrice(variant); pricing != nil {
			logger.With(zap.String("component", "service.pricing")).
				Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, variant))
			return pricing
		}
	}

	if isOpenAIGPT6AstraModel(model) {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-6-astra(static)"))
		return openAIGPT6AstraFallbackPricing
	}
	if openai.IsGPT61TerraModelSpelling(model) {
		if p := s.sharedCatalogPrice("gpt-6.1-terra"); p != nil {
			return p
		}
		return openAIGPT61TerraFallbackPricing
	}
	if openai.IsGPT61SolModelSpelling(model) {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s(static)", model, "gpt-6.1-sol"))
		return openAIGPT61SolFallbackPricing
	}

	if strings.HasPrefix(model, "gpt-5.3-codex") {
		if pricing := s.sharedCatalogPrice("gpt-5.2-codex"); pricing != nil {
			logger.With(zap.String("component", "service.pricing")).
				Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.2-codex"))
			return pricing
		}
	}

	if strings.HasPrefix(model, "gpt-5.6-sol") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.6-sol(static)"))
		return openAIGPT56SolFallbackPricing
	}
	if strings.HasPrefix(model, "gpt-5.6-terra") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.6-terra(static)"))
		return openAIGPT56TerraFallbackPricing
	}
	if strings.HasPrefix(model, "gpt-5.6-luna") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.6-luna(static)"))
		return openAIGPT56LunaFallbackPricing
	}

	if strings.HasPrefix(model, "gpt-5.5-pro") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.5-pro(static)"))
		return openAIGPT55ProFallbackPricing
	}
	if strings.HasPrefix(model, "gpt-5.5") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.5(static)"))
		return openAIGPT55FallbackPricing
	}

	if strings.HasPrefix(model, "gpt-5.4-mini") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.4-mini(static)"))
		return openAIGPT54MiniFallbackPricing
	}

	if strings.HasPrefix(model, "gpt-5.4-nano") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.4-nano(static)"))
		return openAIGPT54NanoFallbackPricing
	}

	if strings.HasPrefix(model, "gpt-5.4") {
		logger.With(zap.String("component", "service.pricing")).
			Info(fmt.Sprintf("[Pricing] OpenAI fallback matched %s -> %s", model, "gpt-5.4(static)"))
		return openAIGPT54FallbackPricing
	}

	if requiresCodexDirectImages(model) {
		return openAIGPTImage26FallbackPricing
	}
	if isOpenAIImageGenerationModel(model) {
		for _, candidate := range []string{"gpt-image-2", "gpt-image-1.5", "gpt-image-1"} {
			if pricing := s.sharedCatalogPrice(candidate); pricing != nil {
				logger.LegacyPrintf("service.pricing", "[Pricing] OpenAI image fallback matched %s -> %s", model, candidate)
				return pricing
			}
		}
		return nil
	}

	// 最终回退到 DefaultTestModel
	defaultModel := strings.ToLower(openai.DefaultTestModel)
	if pricing := s.sharedCatalogPrice(defaultModel); pricing != nil {
		logger.LegacyPrintf("service.pricing", "[Pricing] OpenAI fallback to default model %s -> %s", model, defaultModel)
		return pricing
	}

	return nil
}

// generateOpenAIModelVariants 生成 OpenAI 模型的回退变体列表
func (s *PricingService) generateOpenAIModelVariants(model string, datePattern *regexp.Regexp) []string {
	seen := make(map[string]bool)
	var variants []string

	addVariant := func(v string) {
		if v != model && !seen[v] {
			seen[v] = true
			variants = append(variants, v)
		}
	}

	// 1. 去掉日期版本号: gpt-5.2-20251222 -> gpt-5.2
	withoutDate := datePattern.ReplaceAllString(model, "")
	if withoutDate != model {
		addVariant(withoutDate)
	}

	// 2. 提取基础版本号: gpt-5.2-codex -> gpt-5.2
	// 只匹配纯数字版本号格式 gpt-X 或 gpt-X.Y，不匹配 gpt-4o 这种带字母后缀的
	if matches := openAIModelBasePattern.FindStringSubmatch(model); len(matches) > 1 {
		addVariant(matches[1])
	}

	// 3. 同时去掉日期后再提取基础版本号
	if withoutDate != model {
		if matches := openAIModelBasePattern.FindStringSubmatch(withoutDate); len(matches) > 1 {
			addVariant(matches[1])
		}
	}

	return variants
}

// GetStatus 获取服务状态
func (s *PricingService) GetStatus() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return map[string]any{
		"model_count":  len(s.pricingData),
		"last_updated": s.lastUpdated,
		"local_hash":   s.localHash[:min(8, len(s.localHash))],
	}
}

// ForceUpdate 强制更新
func (s *PricingService) ForceUpdate() error {
	return s.downloadPricingData()
}

// getPricingFilePath 获取价格文件路径
func (s *PricingService) getPricingFilePath() string {
	return filepath.Join(s.cfg.Pricing.DataDir, "model_pricing.json")
}

// getHashFilePath 获取哈希文件路径
func (s *PricingService) getHashFilePath() string {
	return filepath.Join(s.cfg.Pricing.DataDir, "model_pricing.sha256")
}

// ListModelNamesByProvider returns all model names in the catalog whose
// LiteLLMProvider matches the given provider string (case-insensitive).
// The returned slice is sorted alphabetically.
func (s *PricingService) ListModelNamesByProvider(provider string) []string {
	return s.ListModelNamesForPlatform("", provider)
}

func (s *PricingService) ListModelNamesForPlatform(platform, provider string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	provider = strings.ToLower(strings.TrimSpace(provider))
	names := make([]string, 0)
	for name, p := range s.pricingData {
		if strings.EqualFold(p.LiteLLMProvider, provider) {
			names = append(names, name)
			continue
		}
		if platform == PlatformAntigravity && strings.HasPrefix(name, "gemini-") {
			if _, supported := domain.DefaultAntigravityModelMapping[name]; supported {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// isNumeric 检查字符串是否为纯数字
func isNumeric(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// GetIdentifiedModelPricing is deliberately exact (including known normalized
// prefixes). Cache management never guesses a provider price from a substring.
func (s *PricingService) GetIdentifiedModelPricing(model string) *LiteLLMModelPricing {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, candidate := range s.buildModelLookupCandidates(strings.ToLower(strings.TrimSpace(model))) {
		if p := s.sharedCatalogPrice(candidate); p != nil {
			return p
		}
	}
	return nil
}
