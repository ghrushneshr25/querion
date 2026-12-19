package tui

import (
	"strings"

	"github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/ssmparams"
)

func normalizeFilter(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func containsFilter(haystack, needle string) bool {
	for _, part := range strings.Fields(needle) {
		if !strings.Contains(haystack, part) {
			return false
		}
	}
	return true
}

func ssmScalar(params map[string]interface{}, key string) string {
	return ssmparams.Scalar(params, key)
}
