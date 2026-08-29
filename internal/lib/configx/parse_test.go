package configx

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

type TestConfig struct {
	Name    string           `yaml:"name"`
	Port    int              `yaml:"port"`
	Enabled bool             `yaml:"enabled"`
	Nested  TestNestedConfig `yaml:"nested"`
}

type TestNestedConfig struct {
	Host     string             `yaml:"host"`
	Timeout  int                `yaml:"timeout"`
	Settings TestSettingsConfig `yaml:"settings"`
}

type TestSettingsConfig struct {
	MaxRetries int    `yaml:"max_retries"`
	Debug      bool   `yaml:"debug"`
	Secret     string `yaml:"secret"`
}

func createTempYAMLFile(t *testing.T, content map[string]any) string {
	t.Helper()
	tmpFile, err := os.CreateTemp(t.TempDir(), "config-*.yaml")
	require.NoError(t, err)

	data, err := yaml.Marshal(content)
	require.NoError(t, err)

	_, err = tmpFile.Write(data)
	require.NoError(t, err)
	require.NoError(t, tmpFile.Close())

	return tmpFile.Name()
}

func createTempRawYAMLFile(t *testing.T, content string) string {
	t.Helper()
	tmpFile, err := os.CreateTemp(t.TempDir(), "config-*.yaml")
	require.NoError(t, err)

	_, err = tmpFile.WriteString(content)
	require.NoError(t, err)
	require.NoError(t, tmpFile.Close())

	return tmpFile.Name()
}

func setEnvVars(t *testing.T, vars map[string]string) {
	t.Helper()
	for k, v := range vars {
		t.Setenv(k, v)
	}
}

func TestResolveEnvVars_BasicSubstitution(t *testing.T) {
	t.Setenv("MY_HOST", "localhost")
	t.Setenv("MY_PORT", "8080")

	input := []byte(`host: "${MY_HOST}"
port: "${MY_PORT}"`)

	resolved, err := ResolveEnvVars(input)
	require.NoError(t, err)

	assert.Contains(t, string(resolved), "localhost")
	assert.Contains(t, string(resolved), "8080")
}

func TestResolveEnvVars_UnsetVariable(t *testing.T) {
	input := []byte(`host: "${UNSET_VARIABLE_XYZ}"`)

	_, err := ResolveEnvVars(input)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "UNSET_VARIABLE_XYZ")
}

func TestResolveEnvVars_NoPatterns(t *testing.T) {
	input := []byte(`host: "localhost"
port: 8080`)

	resolved, err := ResolveEnvVars(input)
	require.NoError(t, err)
	assert.Equal(t, string(input), string(resolved))
}

func TestResolveEnvVars_MultipleInOneLine(t *testing.T) {
	t.Setenv("SCHEME", "https")
	t.Setenv("DOMAIN", "example.com")

	input := []byte(`url: "${SCHEME}://${DOMAIN}"`)

	resolved, err := ResolveEnvVars(input)
	require.NoError(t, err)
	assert.Contains(t, string(resolved), `https://example.com`)
}

func TestResolveEnvVars_EmptyValue(t *testing.T) {
	t.Setenv("EMPTY_VAR", "")

	input := []byte(`value: "${EMPTY_VAR}"`)

	resolved, err := ResolveEnvVars(input)
	require.NoError(t, err)
	assert.Contains(t, string(resolved), `""`)
}

func TestResolveEnvVars_PartialMatch(t *testing.T) {
	input := []byte(`value: "$NOT_A_PATTERN"`)

	resolved, err := ResolveEnvVars(input)
	require.NoError(t, err)
	assert.Equal(t, string(input), string(resolved))
}

func TestParseYAMLFile_BasicTypes(t *testing.T) {
	yamlContent := map[string]any{
		"name":    "yaml-service",
		"port":    9090,
		"enabled": true,
	}
	filename := createTempYAMLFile(t, yamlContent)

	m, err := ParseYAMLFile(filename)
	require.NoError(t, err)

	assert.Equal(t, "yaml-service", m["name"])
	assert.Equal(t, 9090, m["port"])
	assert.Equal(t, true, m["enabled"])
}

func TestParseYAMLFile_NestedStructs(t *testing.T) {
	yamlContent := map[string]any{
		"name": "nested-service",
		"nested": map[string]any{
			"host":    "127.0.0.1",
			"timeout": 60,
			"settings": map[string]any{
				"max_retries": 3,
				"debug":       false,
				"secret":      "yaml-secret",
			},
		},
	}
	filename := createTempYAMLFile(t, yamlContent)

	m, err := ParseYAMLFile(filename)
	require.NoError(t, err)

	assert.Equal(t, "nested-service", m["name"])
	nested, ok := m["nested"].(map[any]any)
	require.True(t, ok)
	assert.Equal(t, "127.0.0.1", nested["host"])
	assert.Equal(t, 60, nested["timeout"])

	settings, ok := nested["settings"].(map[any]any)
	require.True(t, ok)
	assert.Equal(t, 3, settings["max_retries"])
	assert.Equal(t, false, settings["debug"])
	assert.Equal(t, "yaml-secret", settings["secret"])
}

func TestParseYAMLFile_FileNotFound(t *testing.T) {
	_, err := ParseYAMLFile("/non/existent/file.yaml")
	assert.Error(t, err)
}

func TestParseYAMLFile_WithEnvVars(t *testing.T) {
	t.Setenv("APP_NAME", "env-service")
	t.Setenv("APP_HOST", "env-host")
	t.Setenv("APP_SECRET", "env-secret")

	yamlRaw := `name: "${APP_NAME}"
port: 8000
nested:
  host: "${APP_HOST}"
  timeout: 10
  settings:
    max_retries: 1
    debug: false
    secret: "${APP_SECRET}"
`
	filename := createTempRawYAMLFile(t, yamlRaw)

	m, err := ParseYAMLFile(filename)
	require.NoError(t, err)

	assert.Equal(t, "env-service", m["name"])

	nested, ok := m["nested"].(map[any]any)
	require.True(t, ok)
	assert.Equal(t, "env-host", nested["host"])

	settings, ok := nested["settings"].(map[any]any)
	require.True(t, ok)
	assert.Equal(t, "env-secret", settings["secret"])
}

func TestParseYAMLFile_UnsetEnvVar(t *testing.T) {
	yamlRaw := `name: "${UNSET_CONFIG_VAR_ABC}"
`
	filename := createTempRawYAMLFile(t, yamlRaw)

	_, err := ParseYAMLFile(filename)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "UNSET_CONFIG_VAR_ABC")
}

func TestDeepMerge_Basic(t *testing.T) {
	dst := map[string]any{
		"name": "dst-name",
		"port": 8000,
	}
	src := map[string]any{
		"name":    "src-name",
		"enabled": true,
	}

	result := DeepMerge(dst, src)

	assert.Equal(t, "src-name", result["name"])
	assert.Equal(t, 8000, result["port"])
	assert.Equal(t, true, result["enabled"])
}

func TestDeepMerge_NestedMaps(t *testing.T) {
	dst := map[string]any{
		"name": "dst-name",
		"nested": map[string]any{
			"host":    "dst-host",
			"timeout": 10,
		},
	}
	src := map[string]any{
		"nested": map[string]any{
			"host": "src-host",
			"port": 8080,
		},
	}

	result := DeepMerge(dst, src)

	assert.Equal(t, "dst-name", result["name"])
	nested := ToStringKeyMapAny(result["nested"])
	require.NotNil(t, nested)
	assert.Equal(t, "src-host", nested["host"])
	assert.Equal(t, 10, nested["timeout"])
	assert.Equal(t, 8080, nested["port"])
}

func TestDeepMerge_DeeplyNested(t *testing.T) {
	dst := map[string]any{
		"nested": map[string]any{
			"settings": map[string]any{
				"max_retries": 1,
				"debug":       false,
			},
		},
	}
	src := map[string]any{
		"nested": map[string]any{
			"settings": map[string]any{
				"max_retries": 5,
				"secret":      "new-secret",
			},
		},
	}

	result := DeepMerge(dst, src)

	nested := ToStringKeyMapAny(result["nested"])
	require.NotNil(t, nested)
	settings := ToStringKeyMapAny(nested["settings"])
	require.NotNil(t, settings)

	assert.Equal(t, 5, settings["max_retries"])
	assert.Equal(t, false, settings["debug"])
	assert.Equal(t, "new-secret", settings["secret"])
}

func TestDeepMerge_NilDst(t *testing.T) {
	src := map[string]any{
		"name": "src-name",
	}

	result := DeepMerge(nil, src)

	assert.Equal(t, "src-name", result["name"])
}

func TestMultipleFilenames_CommaSeparated(t *testing.T) {
	file1Content := map[string]any{
		"name": "file1-name",
		"port": 8000,
		"nested": map[string]any{
			"host":    "file1-host",
			"timeout": 10,
			"settings": map[string]any{
				"max_retries": 1,
				"debug":       false,
			},
		},
	}
	file1 := createTempYAMLFile(t, file1Content)

	file2Content := map[string]any{
		"name":    "file2-name",
		"enabled": true,
		"nested": map[string]any{
			"host": "file2-host",
			"settings": map[string]any{
				"max_retries": 3,
			},
		},
	}
	file2 := createTempYAMLFile(t, file2Content)

	files := []string{file1, file2}

	merged := make(map[string]any)
	for _, f := range files {
		m, err := ParseYAMLFile(f)
		require.NoError(t, err)
		merged = DeepMerge(merged, m)
	}

	data, err := yaml.Marshal(merged)
	require.NoError(t, err)

	cfg := TestConfig{}
	err = yaml.Unmarshal(data, &cfg)
	require.NoError(t, err)

	assert.Equal(t, "file2-name", cfg.Name)
	assert.True(t, cfg.Enabled)
	assert.Equal(t, "file2-host", cfg.Nested.Host)
	assert.Equal(t, 3, cfg.Nested.Settings.MaxRetries)

	assert.Equal(t, 8000, cfg.Port)
	assert.Equal(t, 10, cfg.Nested.Timeout)
	assert.False(t, cfg.Nested.Settings.Debug)
}

func TestMultipleFilenames_ThreeFiles_Priority(t *testing.T) {
	file1Content := map[string]any{
		"name": "base",
		"port": 8000,
		"nested": map[string]any{
			"host":    "base-host",
			"timeout": 100,
		},
	}
	file1 := createTempYAMLFile(t, file1Content)

	file2Content := map[string]any{
		"name": "override1",
		"nested": map[string]any{
			"host": "override1-host",
		},
	}
	file2 := createTempYAMLFile(t, file2Content)

	file3Content := map[string]any{
		"name": "override2",
	}
	file3 := createTempYAMLFile(t, file3Content)

	merged := make(map[string]any)
	for _, f := range []string{file1, file2, file3} {
		m, err := ParseYAMLFile(f)
		require.NoError(t, err)
		merged = DeepMerge(merged, m)
	}

	data, err := yaml.Marshal(merged)
	require.NoError(t, err)

	cfg := TestConfig{}
	err = yaml.Unmarshal(data, &cfg)
	require.NoError(t, err)

	assert.Equal(t, "override2", cfg.Name)
	assert.Equal(t, "override1-host", cfg.Nested.Host)
	assert.Equal(t, 8000, cfg.Port)
	assert.Equal(t, 100, cfg.Nested.Timeout)
}

func TestMultipleFilenames_WithSpaces(t *testing.T) {
	file1Content := map[string]any{"name": "file1"}
	file1 := createTempYAMLFile(t, file1Content)

	file2Content := map[string]any{"name": "file2"}
	file2 := createTempYAMLFile(t, file2Content)

	filenames := " " + file1 + " , " + file2 + " "
	files := splitAndTrim(filenames)

	merged := make(map[string]any)
	for _, f := range files {
		if f == "" {
			continue
		}
		m, err := ParseYAMLFile(f)
		require.NoError(t, err)
		merged = DeepMerge(merged, m)
	}

	assert.Equal(t, "file2", merged["name"])
}

func splitAndTrim(s string) []string {
	parts := filepath.SplitList(s)
	if len(parts) == 1 {
		parts = []string{}
		for _, p := range splitByComma(s) {
			p = trimSpace(p)
			if p != "" {
				parts = append(parts, p)
			}
		}
	}
	return parts
}

func splitByComma(s string) []string {
	var result []string
	start := 0
	for i, c := range s {
		if c == ',' {
			result = append(result, s[start:i])
			start = i + 1
		}
	}
	result = append(result, s[start:])
	return result
}

func trimSpace(s string) string {
	start := 0
	end := len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n') {
		end--
	}
	return s[start:end]
}

func TestMultipleFilenames_EmptyFilename(t *testing.T) {
	file1Content := map[string]any{"name": "file1"}
	file1 := createTempYAMLFile(t, file1Content)

	files := []string{file1, "", file1}

	merged := make(map[string]any)
	for _, f := range files {
		if f == "" {
			continue
		}
		m, err := ParseYAMLFile(f)
		require.NoError(t, err)
		merged = DeepMerge(merged, m)
	}

	assert.Equal(t, "file1", merged["name"])
}

func TestEnvVarsInMultipleYAMLFiles(t *testing.T) {
	t.Setenv("FILE_NAME", "env-name")
	t.Setenv("FILE_HOST", "env-host")

	file1Raw := `name: "${FILE_NAME}"
nested:
  host: file1-host
`
	file1 := createTempRawYAMLFile(t, file1Raw)

	file2Raw := `nested:
  host: "${FILE_HOST}"
`
	file2 := createTempRawYAMLFile(t, file2Raw)

	merged := make(map[string]any)
	for _, f := range []string{file1, file2} {
		m, err := ParseYAMLFile(f)
		require.NoError(t, err)
		merged = DeepMerge(merged, m)
	}

	data, err := yaml.Marshal(merged)
	require.NoError(t, err)

	cfg := TestConfig{}
	err = yaml.Unmarshal(data, &cfg)
	require.NoError(t, err)

	assert.Equal(t, "env-name", cfg.Name)
	assert.Equal(t, "env-host", cfg.Nested.Host)
}

func TestToStringKeyMapAny(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected map[string]any
	}{
		{
			name:     "map[string]any",
			input:    map[string]any{"key": "value"},
			expected: map[string]any{"key": "value"},
		},
		{
			name:     "map[any]any",
			input:    map[any]any{"key": "value"},
			expected: map[string]any{"key": "value"},
		},
		{
			name:     "non-map type",
			input:    "string",
			expected: nil,
		},
		{
			name:     "nil",
			input:    nil,
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ToStringKeyMapAny(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// The `:-` form is what lets a placeholder say "may be absent". Everything
// without it stays fatal — see TestResolveEnvVars_UnsetVariable above.
func TestResolveEnvVars_DefaultWhenUnset(t *testing.T) {
	input := []byte(`password: "${UNSET_VARIABLE_XYZ:-}"
host: "${ALSO_UNSET_XYZ:-localhost}"`)

	resolved, err := ResolveEnvVars(input)
	require.NoError(t, err)

	assert.Contains(t, string(resolved), `password: ""`)
	assert.Contains(t, string(resolved), `host: "localhost"`)
}

// A set variable wins over its default, including when the value is empty:
// LookupEnv distinguishes the two and so does this.
func TestResolveEnvVars_DefaultYieldsToSetVariable(t *testing.T) {
	t.Setenv("SET_VARIABLE_XYZ", "real")

	resolved, err := ResolveEnvVars([]byte(`host: "${SET_VARIABLE_XYZ:-fallback}"`))
	require.NoError(t, err)

	assert.Contains(t, string(resolved), "real")
	assert.NotContains(t, string(resolved), "fallback")
}
