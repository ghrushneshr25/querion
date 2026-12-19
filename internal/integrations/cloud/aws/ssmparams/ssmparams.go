package ssmparams

import "fmt"

const (
	LocalPortParameter  = "localPortNumber"
	RemoteHostParameter = "host"
	RemotePortParameter = "portNumber"
	DefaultDocument     = "AWS-StartPortForwardingSessionToRemoteHost"
)

// Scalar returns the scalar value for key from an SSM parameter map.
func Scalar(params map[string]interface{}, key string) string {
	raw, ok := params[key]
	if !ok {
		return ""
	}
	switch v := raw.(type) {
	case string:
		return v
	case []interface{}:
		if len(v) == 0 {
			return ""
		}
		if s, ok := v[0].(string); ok {
			return s
		}
	case []string:
		if len(v) == 0 {
			return ""
		}
		return v[0]
	}
	return fmt.Sprint(raw)
}

// SetScalar stores value for key using the SSM parameter map's slice form.
func SetScalar(params map[string]interface{}, key, value string) {
	params[key] = []string{value}
}
