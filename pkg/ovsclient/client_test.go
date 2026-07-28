package ovsclient

import (
	"testing"
)

func TestDatapathTypeNormalization(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		expected string
	}{
		{"empty means kernel", "", DatapathKernel},
		{"system means kernel", "system", DatapathKernel},
		{"quoted system", "\"system\"", DatapathKernel},
		{"netdev", "netdev", DatapathNetdev},
		{"quoted netdev", "\"netdev\"", DatapathNetdev},
		{"with newline", "netdev\n", DatapathNetdev},
		{"with whitespace", "  netdev  \n", DatapathNetdev},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dt := normalizeDatapathType(tt.raw)
			if dt != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, dt)
			}
		})
	}
}

func normalizeDatapathType(raw string) string {
	dt := raw
	dt = trimAll(dt)
	if dt == "" || dt == DatapathKernel {
		return DatapathKernel
	}
	return dt
}

func trimAll(s string) string {
	s = trimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	return trimSpace(s)
}

func trimSpace(s string) string {
	result := make([]byte, 0, len(s))
	started := false
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' {
			if started {
				result = append(result, s[i])
			}
		} else {
			started = true
			result = append(result, s[i])
		}
	}
	for len(result) > 0 {
		last := result[len(result)-1]
		if last == ' ' || last == '\t' || last == '\n' || last == '\r' {
			result = result[:len(result)-1]
		} else {
			break
		}
	}
	return string(result)
}
