package configx

import (
	"fmt"
	"os"
	"strings"

	"github.com/kotsmile/warrant/internal/lib/validator"
	"gopkg.in/yaml.v2"
)

func ParseAndValidate[TConfig any](filename string) (TConfig, error) {
	var zero TConfig

	filenames := strings.Split(filename, ",")

	merged := make(map[string]any)
	for _, f := range filenames {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}

		m, err := ParseYAMLFile(f)
		if err != nil {
			return zero, fmt.Errorf("parse %q: %w", f, err)
		}

		merged = DeepMerge(merged, m)
	}

	data, err := yaml.Marshal(merged)
	if err != nil {
		return zero, fmt.Errorf("marshal merged config: %w", err)
	}

	var cfg TConfig
	ApplyDefaults(&cfg)

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return zero, fmt.Errorf("unmarshal merged config: %w", err)
	}

	if err := validator.Validator.Struct(cfg); err != nil {
		return zero, err
	}

	return cfg, nil
}

func ParseYAMLFile(filename string) (map[string]any, error) {
	raw, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}

	resolved, err := ResolveEnvVars(raw)
	if err != nil {
		return nil, fmt.Errorf("resolve env vars: %w", err)
	}

	var m map[string]any
	if err := yaml.Unmarshal(resolved, &m); err != nil {
		return nil, err
	}

	return m, nil
}

func DeepMerge(dst, src map[string]any) map[string]any {
	if dst == nil {
		dst = make(map[string]any)
	}

	for key, srcVal := range src {
		dstVal, exists := dst[key]
		if !exists {
			dst[key] = srcVal
			continue
		}

		srcStrMap := ToStringKeyMapAny(srcVal)
		dstStrMap := ToStringKeyMapAny(dstVal)

		if srcStrMap != nil && dstStrMap != nil {
			dst[key] = DeepMerge(dstStrMap, srcStrMap)
		} else {
			dst[key] = srcVal
		}
	}

	return dst
}

func ToStringKeyMapAny(v any) map[string]any {
	switch m := v.(type) {
	case map[string]any:
		return m
	case map[any]any:
		result := make(map[string]any)
		for k, val := range m {
			if key, ok := k.(string); ok {
				result[key] = val
			}
		}
		return result
	default:
		return nil
	}
}
