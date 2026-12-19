package secretjson

import (
	"encoding/json"
	"fmt"
)

func UsernamePassword(raw, userField, passField string) (user, password string, err error) {
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return "", "", fmt.Errorf("parse secret JSON: %w", err)
	}
	return stringField(m, userField), stringField(m, passField), nil
}

func stringField(m map[string]interface{}, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}
