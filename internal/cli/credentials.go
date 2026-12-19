package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/ghrushneshr25/querion/internal/edition"
	"github.com/ghrushneshr25/querion/internal/tokens"
)

func resolveMCPCredential(purpose string) (string, error) {
	if id, secret := os.Getenv("QUERION_CLIENT_ID"), os.Getenv("QUERION_CLIENT_SECRET"); id != "" && secret != "" {
		return id + ":" + secret, nil
	}
	if token := strings.TrimSpace(os.Getenv("QUERION_TOKEN")); token != "" {
		return token, nil
	}
	if edition.IsCommercial() {
		return "", fmt.Errorf("set QUERION_CLIENT_ID and QUERION_CLIENT_SECRET (created in your Querion account) or QUERION_TOKEN for %s", purpose)
	}
	tk, err := tokens.Load()
	if err != nil {
		return "", err
	}
	return tk.MCP, nil
}

func resolveDaemonAdminToken() (string, error) {
	if token := strings.TrimSpace(os.Getenv("QUERION_TOKEN")); token != "" {
		return token, nil
	}
	if edition.IsCommercial() {
		return "", fmt.Errorf("QUERION_TOKEN is required for platform daemon authentication")
	}
	tk, err := tokens.Load()
	if err != nil {
		return "", err
	}
	return tk.Admin, nil
}
