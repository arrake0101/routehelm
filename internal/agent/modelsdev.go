package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed seed_models_dev.json
var seedModelsDevJSON []byte

type rawModelsDevModel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ToolCall  bool   `json:"tool_call"`
	Reasoning bool   `json:"reasoning"`
	Limit     struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
	Cost *struct {
		Input  float64 `json:"input"`
		Output float64 `json:"output"`
	} `json:"cost"`
}

type rawModelsDevProvider struct {
	ID     string                       `json:"id"`
	Name   string                       `json:"name"`
	API    string                       `json:"api"`
	Models map[string]rawModelsDevModel `json:"models"`
}

type cachedModelsFile struct {
	SyncedAt  string                          `json:"syncedAt"`
	Providers map[string]rawModelsDevProvider `json:"providers"`
}

type ModelsDevSyncer struct {
	cachePath string
	mu        sync.RWMutex
	loaded    bool
	catalog   ModelsDevCatalog
}

func NewModelsDevSyncer(homeDir string) *ModelsDevSyncer {
	cachePath := ""
	if strings.TrimSpace(homeDir) != "" {
		cachePath = filepath.Join(homeDir, "models_dev_cache.json")
	}
	return &ModelsDevSyncer{cachePath: cachePath}
}

func loadInitialCatalog(cachePath string) ModelsDevCatalog {
	if cachePath != "" {
		if raw, err := os.ReadFile(cachePath); err == nil {
			var cf cachedModelsFile
			if err := json.Unmarshal(raw, &cf); err == nil && len(cf.Providers) > 0 {
				return buildCatalog("cache", cf.SyncedAt, "", cf.Providers)
			}
		}
	}
	var seed map[string]rawModelsDevProvider
	_ = json.Unmarshal(seedModelsDevJSON, &seed)
	return buildCatalog("seed", "embedded", "", seed)
}

func (s *ModelsDevSyncer) ensureLoaded() {
	s.mu.RLock()
	loaded := s.loaded
	s.mu.RUnlock()
	if loaded {
		return
	}
	cat := loadInitialCatalog(s.cachePath)
	s.mu.Lock()
	if !s.loaded {
		s.catalog = cat
		s.loaded = true
	}
	s.mu.Unlock()
}

func (s *ModelsDevSyncer) Catalog() ModelsDevCatalog {
	s.ensureLoaded()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.catalog
}

func (s *ModelsDevSyncer) Sync(ctx context.Context) (ModelsDevCatalog, error) {
	targetURL := strings.TrimSpace(os.Getenv("ROUTEHELM_MODELSDEV_URL"))
	if targetURL == "" {
		targetURL = "https://models.dev/api.json"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return s.fallbackWithWarning(err.Error()), err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return s.fallbackWithWarning(err.Error()), err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("models.dev HTTP %d", resp.StatusCode)
		return s.fallbackWithWarning(msg), fmt.Errorf("%s", msg)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 20*1024*1024))
	if err != nil {
		return s.fallbackWithWarning(err.Error()), err
	}

	var rawMap map[string]rawModelsDevProvider
	if err := json.Unmarshal(body, &rawMap); err != nil || len(rawMap) == 0 {
		msg := "malformed models.dev JSON payload"
		if err != nil {
			msg = err.Error()
		}
		return s.fallbackWithWarning(msg), fmt.Errorf("%s", msg)
	}

	syncedAt := time.Now().UTC().Format(time.RFC3339)
	if s.cachePath != "" {
		cf := cachedModelsFile{SyncedAt: syncedAt, Providers: rawMap}
		if b, merr := json.Marshal(cf); merr == nil {
			dir := filepath.Dir(s.cachePath)
			_ = os.MkdirAll(dir, 0o700)
			if tf, cerr := os.CreateTemp(dir, "models_dev_cache.*.tmp"); cerr == nil {
				tmpPath := tf.Name()
				_, werr := tf.Write(b)
				serr := tf.Sync()
				clerr := tf.Close()
				_ = os.Chmod(tmpPath, 0o600)
				if werr == nil && serr == nil && clerr == nil {
					if rerr := os.Rename(tmpPath, s.cachePath); rerr != nil {
						_ = os.Remove(tmpPath)
					}
				} else {
					_ = os.Remove(tmpPath)
				}
			}
		}
	}

	cat := buildCatalog("online", syncedAt, "", rawMap)
	s.mu.Lock()
	s.catalog = cat
	s.loaded = true
	s.mu.Unlock()
	return cat, nil
}

func (s *ModelsDevSyncer) fallbackWithWarning(warn string) ModelsDevCatalog {
	s.ensureLoaded()
	s.mu.RLock()
	cat := s.catalog
	s.mu.RUnlock()
	cat.SyncWarning = warn
	return cat
}

func (s *ModelsDevSyncer) SearchModels(query, providerFilter string) []CatalogModel {
	cat := s.Catalog()
	q := strings.ToLower(strings.TrimSpace(query))
	pf := strings.ToLower(strings.TrimSpace(providerFilter))

	var out []CatalogModel
	for _, p := range cat.Providers {
		if pf != "" && strings.ToLower(p.ID) != pf {
			continue
		}
		for _, m := range p.Models {
			if q == "" ||
				strings.Contains(strings.ToLower(m.ID), q) ||
				strings.Contains(strings.ToLower(m.Name), q) ||
				strings.Contains(strings.ToLower(p.ID), q) ||
				strings.Contains(strings.ToLower(p.Name), q) {
				out = append(out, m)
			}
		}
	}
	return out
}

func buildCatalog(source, syncedAt, warn string, raw map[string]rawModelsDevProvider) ModelsDevCatalog {
	pKeys := make([]string, 0, len(raw))
	for k := range raw {
		pKeys = append(pKeys, k)
	}
	sort.Strings(pKeys)

	// Pin core providers first in canonical order
	coreOrder := []string{"opencode-go", "ollama-cloud", "openrouter", "openai", "anthropic", "deepseek", "google"}
	ordered := make([]string, 0, len(pKeys))
	seen := make(map[string]bool)
	for _, cid := range coreOrder {
		if _, ok := raw[cid]; ok {
			ordered = append(ordered, cid)
			seen[cid] = true
		}
	}
	for _, k := range pKeys {
		if !seen[k] {
			ordered = append(ordered, k)
		}
	}

	providers := make([]CatalogProvider, 0, len(ordered))
	totalModels := 0
	for _, pid := range ordered {
		rp := raw[pid]
		id := rp.ID
		if id == "" {
			id = pid
		}
		name := rp.Name
		if name == "" {
			name = id
		}
		mKeys := make([]string, 0, len(rp.Models))
		for mk := range rp.Models {
			mKeys = append(mKeys, mk)
		}
		sort.Strings(mKeys)

		models := make([]CatalogModel, 0, len(mKeys))
		for _, mk := range mKeys {
			rm := rp.Models[mk]
			mid := rm.ID
			if mid == "" {
				mid = mk
			}
			mname := rm.Name
			if mname == "" {
				mname = mid
			}
			cm := CatalogModel{
				ID:         mid,
				ProviderID: id,
				Name:       mname,
				ContextLen: rm.Limit.Context,
				OutputLen:  rm.Limit.Output,
				ToolCall:   rm.ToolCall,
				Reasoning:  rm.Reasoning,
			}
			if rm.Cost != nil {
				cm.InputCost = rm.Cost.Input
				cm.OutputCost = rm.Cost.Output
			}
			models = append(models, cm)
			totalModels++
		}
		providers = append(providers, CatalogProvider{
			ID:     id,
			Name:   name,
			API:    rp.API,
			Models: models,
		})
	}

	return ModelsDevCatalog{
		Source:        source,
		SyncedAt:      syncedAt,
		ProviderCount: len(providers),
		ModelCount:    totalModels,
		SyncWarning:   warn,
		Providers:     providers,
	}
}
